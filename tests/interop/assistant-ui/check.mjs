// Unmodified @assistant-ui/react-a2a A2AClient against a running agentiplexd.
// Env: DAEMON_URL (origin), TOKEN (optional bearer).
import { A2AClient } from "@assistant-ui/react-a2a";
import assert from "node:assert/strict";

const origin = process.env.DAEMON_URL;
const token = process.env.TOKEN;
const client = new A2AClient({
  baseUrl: origin,
  basePath: "/a2a/rest",
  headers: token ? { Authorization: `Bearer ${token}` } : {},
});
const msg = (id, text) => ({ messageId: id, role: "user", parts: [{ text }] });
const run = Date.now();
const pass = (name, extra = "") => console.log(`PASS ${name} ${extra}`);

const card = await client.getAgentCard();
assert.ok(card.supportedInterfaces.some((i) => i.protocolBinding === "HTTP+JSON" && i.protocolVersion === "1.0"));
pass("card discovery", card.supportedInterfaces.map((i) => i.protocolBinding).join(","));

// 1. objective over message:stream -> verdict artifact + terminal COMPLETED
const events = [];
let id;
for await (const ev of client.streamMessage(msg(`ok-${run}`, "Review this architecture."))) {
  events.push(ev);
  id = ev.task?.id ?? ev.event?.taskId ?? id;
}
const last = events.at(-1);
assert.equal(last.event?.status.state, "completed", JSON.stringify(last));
const art = events.find((e) => e.type === "artifactUpdate").event.artifact.parts[0].text;
assert.match(art, /VERDICT/);
assert.ok(events.filter((e) => e.type === "statusUpdate").length >= 2, "progress updates");
pass("message:stream", `${events.map((e) => e.type).join(">")} verdict="${art}"`);

// 2. GetTask shows the same final result
const task = await client.getTask(id);
assert.equal(task.status.state, "completed");
assert.equal(task.artifacts[0].parts[0].text, art);
pass("tasks/{id}", task.status.state);

// 3. disconnect: abort the stream after the first event; work continues, subscribe re-attaches
const ctl = new AbortController();
let id2;
try {
  for await (const ev of client.streamMessage(msg(`ab-${run}`, "Second objective."), undefined, undefined, ctl.signal)) {
    id2 = ev.task?.id ?? ev.event?.taskId;
    ctl.abort();
  }
} catch (e) {
  assert.equal(e.name, "AbortError");
}
assert.ok(id2);
const mid = await client.getTask(id2);
assert.ok(["submitted", "working", "completed"].includes(mid.status.state), mid.status.state);
let end;
for await (const ev of client.subscribeToTask(id2)) end = ev;
assert.equal((await client.getTask(id2)).status.state, "completed");
pass("abort + subscribeToTask re-attach", `state after abort=${mid.status.state}`);

// 4. listTasks and cancel of a terminal task
const list = await client.listTasks({});
assert.ok(list.tasks.length >= 2);
await assert.rejects(client.cancelTask(id2), (e) => (console.log(`     cancel terminal -> ${e.status ?? ""} ${e.message}`), true));
pass("listTasks + cancel(terminal) is an error");

// 5. blocked objective -> FAILED (never INPUT_REQUIRED)
const b = await client.sendMessage(msg(`bl-${run}`, "BLOCK this objective."), { returnImmediately: true });
let t = b;
for (let i = 0; i < 60 && t.status.state !== "failed"; i++) {
  await new Promise((r) => setTimeout(r, 500));
  t = await client.getTask(b.id);
}
assert.equal(t.status.state, "failed");
pass("sendMessage + getTask, blocked -> failed", t.status.message?.parts?.[0]?.text ?? "");
console.log("ALL PASS");
