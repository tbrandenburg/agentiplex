# Native A2A ingress

Agentiplex exposes A2A 1.0 over two bindings and its own Agent Card at `/.well-known/agent-card.json`. The official Go SDK supplies both transports; see [Protocol bindings](#protocol-bindings).

## Protocol bindings

The Agent Card advertises two interfaces, both A2A version 1.0 and both served by the same request handler, so they share admission, caller identity, durable task records, `messageId` idempotency (an identical retry across bindings returns the same task; a conflicting payload is `InvalidParams`) and protocol errors.

| Binding | Interface URL | Routes |
|---|---|---|
| JSON-RPC | `<public_url>/a2a` | `SendMessage`, `SendStreamingMessage`, `GetTask`, `ListTasks`, `CancelTask`, `SubscribeToTask` |
| HTTP+JSON | `<public_url>/a2a/rest` | `POST /message:send`, `POST /message:stream`, `GET /tasks/{id}`, `GET /tasks`, `POST /tasks/{id}:cancel`, `GET /tasks/{id}:subscribe` (relative to the interface URL) |

Supported on both: `SendMessage`, `SendStreamingMessage`, `GetTask`, `ListTasks`, `CancelTask` and `SubscribeToTask`; the card advertises `streaming`. Not supported on either (standard errors): push notifications and the extended card; the card advertises neither.

## Team-objective skill

Send an objective as ordinary text; no target, extension or Agentiplex SDK is needed. The team collaborates and its own verdict is returned as a text artifact of one A2A task.

```sh
# JSON-RPC
curl -fsS http://127.0.0.1:8080/a2a -H 'Content-Type: application/json' -H 'A2A-Version: 1.0' -d '{
  "jsonrpc":"2.0","id":1,"method":"SendMessage",
  "params":{"message":{"messageId":"obj-1","role":"ROLE_USER","parts":[{"text":"Review this architecture and recommend."}]},"configuration":{"returnImmediately":true}}
}'
# HTTP+JSON, streaming (SSE): initial task, status updates, final artifact and terminal status
curl -N http://127.0.0.1:8080/a2a/rest/message:stream -H 'Content-Type: application/json' -H 'A2A-Version: 1.0' -d '{
  "message":{"messageId":"obj-2","role":"ROLE_USER","parts":[{"text":"Review this architecture and recommend."}]}}'
# Re-attach, list, cancel
curl -N http://127.0.0.1:8080/a2a/rest/tasks/TASK_ID:subscribe -H 'A2A-Version: 1.0'
curl -fsS http://127.0.0.1:8080/a2a/rest/tasks -H 'A2A-Version: 1.0'
curl -fsS -X POST http://127.0.0.1:8080/a2a/rest/tasks/TASK_ID:cancel -H 'A2A-Version: 1.0'
```

**Bootstrap convention.** With exactly one configured pool (the team's entry candidates), the first message goes to a member picked by the same capacity-aware, rotating selection as pool dispatch; that member alone may resolve the task. Without a pool, a team of exactly one registered agent sends to that agent. Otherwise (several agents without a pool, or several pools), the request is rejected as unsupported; nothing is guessed or broadcast. The receiving agent and its teammates decide how to collaborate. Individual completed deliveries never complete the task: the objective completes only when an authorized participant explicitly resolves it (MCP/CLI).

| Objective state | A2A task state |
|---|---|
| submitted / working (including later turns) | SUBMITTED / WORKING |
| resolved done (verdict is the text artifact) | COMPLETED |
| resolved blocked or uncertain, or follow-through exhausted | FAILED (status message explains; never INPUT_REQUIRED) |
| canceled by the caller | CANCELED |

**Streaming.** `SendStreamingMessage` and `SubscribeToTask` emit the current task, status updates, then the verdict artifact and terminal status, and end at a terminal state. Closing the connection never cancels work: re-attach with `SubscribeToTask`. Subscribing to a terminal task is `UnsupportedOperation`; use `GetTask`. Blocking `SendMessage` and `GetTask` show the same final result.

**Cancel and list.** `CancelTask` succeeds only while no admitted work is running; otherwise `TaskNotCancelable` and the work stays visible (no false cancellation, no downstream replay). `ListTasks` is caller-scoped, newest first, paged, and filterable by context, status and timestamp.

**Limits.** One open objective at a time; a second is `UnsupportedOperation`. In secure mode only the operator may submit objectives. A new objective in an existing `contextId` is a new task. Duplicate `messageId` returns the same task; conflicting text is `InvalidParams`.

### Browser access (CORS)

CORS is off by default. `server.allowed_browser_origins` (`AGENTIPLEX_SERVER_ALLOWED_BROWSER_ORIGINS`, comma separated) lists exact origins (`scheme://host[:port]`, no path, no wildcard; validated at start-up). Only the Agent Card and the HTTP+JSON routes are affected; JSON-RPC and every other route stay closed to browsers. For a listed origin the server answers preflights (`Authorization`, `Content-Type`, `A2A-Version`, `A2A-Extensions`; `GET, POST, OPTIONS`; `Max-Age` 600) and echoes that origin with `Vary: Origin`. Other origins get no CORS headers (preflight: 403). Credentials are never relaxed: in authenticated deployments the preflight is the only unauthenticated request, actual requests still need TLS and a bearer credential, and an origin outside the list keeps being refused for mutations.

## Independent clients: Agentilogue and assistant-ui

Agentiplex is one standard A2A agent; any A2A client may use it with no Agentiplex-specific code. Two unmodified clients were exercised against a real daemon. **Verified** and **not verified** results are listed separately.

### Quickstart (provider-free)

Prerequisite: the daemon must list the client's browser origin (see [Browser access](#browser-access-cors)). A browser reaches only the Agent Card and the HTTP+JSON routes, never JSON-RPC.

```sh
# one registered agent is the bootstrap target; the origin is the Agentilogue page origin
AGENTIPLEX_SERVER_ALLOWED_BROWSER_ORIGINS=http://127.0.0.1:3000 agentiplexd --listen 127.0.0.1:8080 --mcp
agentiplex register lead http://127.0.0.1:8001
```

In Agentilogue open **Agents > Add agent**, protocol **A2A**, URL `http://127.0.0.1:8080` (the card is found at `/.well-known/agent-card.json`), authentication None, save, choose it under **Run with** and send a plain text objective. Agentilogue picks the card's HTTP+JSON interface first.

### Verified (2026-12-22)

| Item | Version |
|---|---|
| Agentiplex | `agentiplexd v0.2.9-0.20261222105602-9ea2f5fed7b3` (commit `9ea2f5f`), embedded JetStream, Linux |
| Agentilogue | 0.2.12, commit `eef6a682f26c8471ed1b8ceb81ea6e6e576486df`, `next start`, Node 24.22.1, Bun 1.4.4 |
| `@assistant-ui/react-a2a` | 0.2.54 (the version Agentilogue pins) |

- **Agentilogue, unmodified, via the Agents dialog:** the card was discovered ("A2A ready"), a plain objective with no target ran as one task and the final verdict artifact rendered (`completed`, 1 artifact). A second objective whose agent resolved `blocked` ended `failed` with the blocker text and an error banner. The lead was a scripted provider-free stand-in that replied in turn 1 and resolved through the real MCP `resolve_request` tool in turn 2, so the verdict was distinct from the first-turn reply. The page origin is cross-origin and only HTTP+JSON is CORS-enabled, so this run necessarily used HTTP+JSON. Screenshots were taken locally under `.playwright-mcp/` and are not committed.
- **Unmodified `A2AClient`:** [tests/interop/assistant-ui](../tests/interop/assistant-ui/README.md) (`make a2a-interop-check`, optional, not in CI) verifies card discovery, `message:stream` (task, status updates, verdict artifact, terminal status), `GetTask`, stream abort followed by `:subscribe` re-attach while the task kept running, `ListTasks`, a refused cancel of a terminal task (`FAILED_PRECONDITION`) and a blocked objective ending `failed`.
- **Go CI regression, no provider:** `tests/integration/a2a_browser_client_wire_test.go` (client request shapes, preflight for every route, error bodies, refused cancel leaves the task visible) plus the existing HTTP+JSON and objective tests.

### Not verified, and limits

- **Real model-backed multi-agent Agentilogue run: not done.** It needs the OpenCode gateways and model credentials of the [three-agent quickstart](../README.md#three-real-agents). The intended procedure is that quickstart plus the steps above with the lead resolving through `agentiplex_resolve_request`; until run, evidence of collaboration beyond the scripted lead is absent.
- **JSON-RPC through Agentilogue: not exercised** (it prefers HTTP+JSON and JSON-RPC is closed to browsers by design). JSON-RPC is covered only by the Go SDK client tests.
- **Bearer auth through Agentilogue/assistant-ui: not exercised** (secure mode requires HTTPS and tokens). Server-side secure behavior is covered by Go tests.
- **Input-required:** objectives never emit it. **Cancel:** only while no admitted work runs, otherwise `TaskNotCancelable` and the task stays visible. **Disconnect:** aborting a client request neither cancels nor replays work; re-attach with `:subscribe` by task ID (verified with `A2AClient`). Agentilogue does not restore task IDs after a reload and treats Stop/error as an unknown outcome (its own documented experimental limit); recovery is a server/API property, not a UI guarantee.
- Not a conformance claim: the A2A TCK was not run.

## Direct-send skill

The input is one native A2A data part with exactly these fields:

```json
{"operation":"send","target":"architect","text":"Review requirement 42"}
```

Use a fresh user-role A2A message with a unique messageId. Both A2A 1.0 bindings are supported. The structured payload is Agentiplex's application skill contract, not an A2A routing extension or transport standard.

The returned A2A task belongs to Agentiplex; its ID also identifies the durable delivery. Downstream task and context IDs are separate correlation fields. On retry, reuse the original messageId and identical target/text. A changed payload with the same messageId is rejected. Message IDs are scoped to the authenticated caller and remembered for the delivery retention window (default 7 days); after that the same messageId starts a new operation. A retry of an accepted task resumes observation of the saved downstream task and never sends it again. MCP/REST idempotency keys are a separate, required, per-caller namespace.

SendMessage with returnImmediately=true returns after durable enqueue. The default blocking mode waits for a terminal/intervention state, bounded by the configured delivery timeout and request cancellation. If that wait times out, work is not canceled; retry the same messageId with returnImmediately=true to obtain the existing task and poll GetTask. GetTask works across daemon restart and never exposes CLI-only delivery records as A2A tasks.

| Delivery state | Bus task state |
|---|---|
| queued | SUBMITTED |
| attempting / accepted | WORKING |
| completed | COMPLETED |
| failed | FAILED |
| uncertain | FAILED (bus cannot confirm outcome; NOT evidence that the remote task failed) |
| suspended | INPUT_REQUIRED (WORKING if a reply is queued) |
| input-required | INPUT_REQUIRED (not resumable) |
| auth-required | AUTH_REQUIRED |

The original downstream message/task JSON is returned as a data artifact named downstream-response. Agentiplex-specific metadata under https://github.com/tbrandenburg/agentiplex exposes deliveryState, target and downstream task/context references. History contains the reconstructed original structured input (historyLength=0 omits it). Direct native A2A-to-A2A tasks support same-task text continuation as described below. Push notifications and multi-tenant routing remain unsupported. Unsupported operations return native A2A errors and are not advertised.

## Provider-free demo

Start the daemon and independent simulator from [FOUNDATION.md](FOUNDATION.md), register architect using the CLI. The following example uses ordinary HTTP JSON-RPC (no Agentiplex SDK required):

```sh
curl -fsS http://127.0.0.1:8080/.well-known/agent-card.json
curl -fsS http://127.0.0.1:8080/a2a -H 'Content-Type: application/json' -H 'A2A-Version: 1.0' -d '{
  "jsonrpc":"2.0","id":1,"method":"SendMessage",
  "params":{"message":{"messageId":"demo-native-1","role":"ROLE_USER","parts":[{"data":{"operation":"send","target":"architect","text":"Review requirement 42"}}]},"configuration":{"returnImmediately":true}}
}'
```

Read the returned task ID and query it with GetTask:

```sh
curl -fsS http://127.0.0.1:8080/a2a -H 'Content-Type: application/json' -H 'A2A-Version: 1.0' -d '{
  "jsonrpc":"2.0","id":2,"method":"GetTask","params":{"id":"REPLACE_WITH_TASK_ID"}
}'
```

The official independent A2A Go client is exercised in the integration tests. Use a different messageId to submit new work.

## Deployment and trust

`server.public_url` / `--public-url` / `AGENTIPLEX_SERVER_PUBLIC_URL` sets the advertised origin; loopback listeners default to the actual bound address. Non-loopback listeners require an explicit advertised origin and the existing trusted-network opt-in. Docker defaults to an internal loopback listener; use the secure deployment or explicitly configure an isolated demo listener and matching advertised origin. No Host header inference.

Without the secured configuration below the service is trusted-local only (loopback, no authentication); never expose it. For remote agents use the secured topology in [DEPLOYMENT.md](DEPLOYMENT.md#distributed-deployment-agents-on-other-hosts).

## Merge gates

- Official SDK client resolves the Agent Card and submits a structured request.
- Duplicate messageId does not duplicate delivery, including across a daemon restart.
- Blocking and immediate return modes; offline queue survives restart and completes.
- Unknown tasks, invalid payloads and unsupported operations return errors.
- Existing outbound/CLI tests remain green; Checks builds, runs race tests, vets and smoke-tests the container.

## Collaboration skills (PR #3)

The same structured data contract accepts operation=broadcast (target is a group ID) and operation=dispatch (target is a pool ID). Broadcast tasks return a broadcast-recipients artifact with child IDs and statuses; a partial result maps to A2A FAILED with deliveryState=partial. Dispatch metadata includes assignedAgent. See [COLLABORATION.md](COLLABORATION.md). Structured skills return their task through `GetTask`; streaming events are produced for team objectives. The separate admin event SSE API is not an A2A transport.

## Authenticated deployment (PR #7)

With secure server configuration, the public Agent Card advertises bearer authentication and A2A requests require the caller's own agent token (or the operator token) over verified HTTPS. The server resolves it to the caller ID; `messageId` identity is scoped by caller (two agents may use the same `messageId` independently, a retry by the same agent returns its existing task) and `GetTask` returns only the caller's own tasks (others are TaskNotFound). Outbound A2A bearer or X-MCP-Key credentials are configured by explicitly allowed HTTPS origin and mounted file; they are not accepted from registered cards or stored in JetStream. See [DEPLOYMENT.md](DEPLOYMENT.md).

## Long-running accepted tasks

SendMessage requests return immediately when supported. The per-request delivery.timeout is a transport/blocking ingress wait budget, not a remote execution deadline. delivery.max_attempts limits pre-submission reachability. Once a downstream task ID is known, Agentiplex observes it via GetTask indefinitely, at delivery.task_poll_interval (zero inherits retry_delay), with exponential backoff up to one minute for consecutive failed lookups. A failed/mismatched lookup retains accepted state, last valid result, task ID, assignment and busy reservation; detail, pollFailures and lastObservedAt distinguish lost observability from a confirmed terminal outcome. Successful lookup resets failures. State survives restart. No automatic replay, task cancellation or reassignment. A permanently missing remote task may require future explicit reconciliation; it is not safe to infer execution failure from lost contact. Old terminal uncertain records remain terminal.

## Durable input-required continuation (direct native A2A)

For a direct native A2A send to a native A2A endpoint, a downstream
INPUT_REQUIRED task with task and context IDs becomes a nonterminal
`suspended` delivery. GetTask returns INPUT_REQUIRED and the downstream
status message parts. The task survives daemon restart and terminal-record
retention, with the original endpoint reserved. No worker or HTTP connection
is held while waiting. The existing broker work item is redelivered for
read-only observation once a minute (or at an explicitly configured
delivery.task_poll_interval). No automatic execution or approval occurs.

SendMessage with a new messageId, the existing Agentiplex taskId, matching
contextId (if provided), user role and one plain text part admits a reply.
Use returnImmediately=true and poll GetTask. The receipt may remain WORKING
until the next observation. If a poll is in flight, retry the same messageId
after the transient server error. The message ID is scoped to the task:
identical retries return the same task; conflicting text is rejected.
At most one reply is queued at a time; the retained task supports up to 256
distinct continuation messages. The original task/context/endpoint are pinned.

Before forwarding, the worker observes the downstream task. If the task or
interruption changed, the reply is not forwarded; inspect the resulting
status. The downstream agent must validate authorization and stale decisions.
Once the continuation attempt is persisted, a lost response or crash is
uncertain, never blindly replayed. The existing operator abandonment operation
can release a suspended reservation after independently confirming remote
execution stopped.

This is generic text continuation, not an approval engine. Do not send secrets
in persisted text. The downstream runtime must persist its own execution
context and enforce the approval policy. AUTH_REQUIRED, CLI/MCP submissions,
collections, ACP/AHP and until-done retain their existing intervention semantics.
Older terminal intervention records are not automatically reopened.
