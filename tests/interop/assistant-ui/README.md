# assistant-ui A2A interop check (optional, manual)

Runs the **unmodified** `@assistant-ui/react-a2a` 0.2.54 `A2AClient` (HTTP+JSON) against a real `agentiplexd` (embedded broker, free loopback ports, private temp storage). Not part of `make check` or CI; it needs Go, Node 22+ and npm network access.

```sh
make a2a-interop-check          # or: bash tests/interop/assistant-ui/run.sh
```

`run.sh` builds the daemon and CLI, starts them plus `lead-agent.mjs` (a scripted, provider-free stand-in for a team member: turn 1 replies, turn 2 resolves the objective through the real MCP `resolve_request` tool), registers it, runs `check.mjs`, and stops only the processes it started. Set `TMPDIR=/dev/shm` if `/` is nearly full.

Against an existing daemon with at least one registered agent that can resolve objectives: `DAEMON_URL=http://127.0.0.1:8080 TOKEN=... npm run check` (`TOKEN` is an optional bearer; the bearer variant was not run).

Checks: card discovery, `message:stream`, `tasks/{id}`, stream abort followed by `:subscribe`, `tasks` list, refused cancel of a terminal task, blocked objective -> `failed`. Expected last line: `ALL PASS`.
