// Scripted provider-free team lead: turn 1 plain reply, turn 2 resolves the
// objective through the real MCP tool (verdict), or "blocked" if the objective
// text contains BLOCK. Not part of Agentiplex; it plays the agent's role only.
import http from "node:http";

const port = Number(process.env.LEAD_PORT);
const daemon = process.env.DAEMON_URL;
const pause = Number(process.env.TURN_MS ?? 1500);
const base = `http://127.0.0.1:${port}`;
const card = {
  name: "lead", description: "Scripted lead", version: "0.1.0",
  supportedInterfaces: [{ url: `${base}/invoke`, protocolBinding: "JSONRPC", protocolVersion: "1.0" }],
  capabilities: { streaming: false, pushNotifications: false },
  defaultInputModes: ["text/plain"], defaultOutputModes: ["text/plain"],
  skills: [{ id: "lead", name: "lead", description: "lead", tags: ["lead"] }],
};
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function resolve(text, outcome) {
  const id = /request (\S+?);/.exec(text)[1];
  const act = /activation (\S+?);/.exec(text)[1];
  const result = outcome === "done" ? "VERDICT: approve with two follow-ups." : "BLOCKED: missing input.";
  const res = await fetch(`${daemon}/mcp`, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream" },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "resolve_request", arguments: { requestId: id, activationId: act, outcome, result } } }),
  });
  const out = await res.json();
  if (out.result?.isError) throw new Error(JSON.stringify(out.result.content));
}

http.createServer(async (req, res) => {
  if (req.url === "/.well-known/agent-card.json") return res.end(JSON.stringify(card));
  let raw = "";
  for await (const c of req) raw += c;
  const rpc = JSON.parse(raw);
  const text = rpc.params.message.parts.map((p) => p.text ?? "").join(" ");
  await sleep(pause);
  let reply = "Turn 1: acknowledged, collaborating.";
  if (text.includes("continuation of the SAME objective")) {
    await resolve(text, text.includes("BLOCK") ? "blocked" : "done");
    reply = "Resolved the objective.";
  }
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify({ jsonrpc: "2.0", id: rpc.id, result: { message: { messageId: `r-${Date.now()}`, role: "ROLE_AGENT", parts: [{ text: reply }] } } }));
}).listen(port, "127.0.0.1");
