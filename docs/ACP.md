# Native ACP configuration

Managed ACP is opt-in (static `runtimes:` or, for dynamic processes, `registry.allow_command_registration`). The initial local-process implementation requires Linux and embedded JetStream with synchronous writes (the default). Use a trusted operator-owned configuration and disposable workspaces. There is no runtime-management API and no gateway.

```yaml
runtimes:
  local:
    protocol: acp
    command: [opencode, acp]
    # pass_env: [ANTHROPIC_API_KEY]
registry:
  agents:
    lead: {runtime: local, cwd: /workspace/lead}
    expert: {runtime: local, cwd: /workspace/expert}
    critic: {runtime: local, cwd: /workspace/critic}
    architect: {url: "http://localhost:9001"}
```

Create the directories and configure the native runtime in each workspace. The A2A agent must already be reachable. Start `agentiplexd --config team.yaml`; use existing `agents list`, `send lead "..." --wait`, and `messages status ID`. The ACP test model and native configuration belong in the workspace, not the middleware.

The daemon launches one process per declared runtime, directly (no shell), with a private persistent runtime HOME under the embedded storage directory and an explicit environment allowlist. Only named provider variables in `pass_env` are forwarded. The process runs as the daemon OS user: neither separate directories, private HOME nor ACP permission callbacks are an OS security sandbox. Do not run untrusted agents or use daemon credentials in runtime configuration. Separate sessions do not themselves establish MCP identity. Authenticated directory-specific configuration is verified as described below.

The registry stores the native session ID, canonical cwd and a configuration fingerprint. Startup restores bindings before delivery workers. On an unsupported or failed session load, the agent stays unavailable; no replacement conversation is created. If session creation was interrupted, or an earlier accepted/attempting ACP turn is unobservable, the registry retains a blocked entry and existing delivery records are reconciled as uncertain, never replayed. Inspect the records and independently establish that prior execution stopped. To deliberately start a new conversation, remove the old agent using the existing operator API/CLI after pending deliveries/collections are resolved, then restart with the declaration; this is not continuation of the old session.

Linux parent-death signaling stops the direct managed child if the daemon dies, and orderly shutdown kills and reaps it. This is not a generic process-tree supervisor: deployments that allow runtime-spawned descendants need a service/container cgroup and an appropriate kill policy. No automatic runtime restart, external-broker ownership, runtime migration or automatic session recreation is implemented.

## Dynamic session registration

A session can be added to an already-running, operator-approved runtime without restarting the daemon:

```bash
agentiplex register developer acp codex --cwd /workspace/developer
```

`codex` is a runtime ID from the `runtimes:` block, never an executable; `--cwd` must be an existing absolute directory **on the daemon host** (symlinks are resolved). REST: `POST /api/v1/agents` with `{"id","protocol":"acp","runtime","cwd"}`, under the same operator authorization as every registration. No runtime is created or reconfigured and no provider authentication is performed; credentials must already be forwarded through `pass_env`. Because a runtime declaration still requires at least one statically declared agent referencing it, an approved runtime is made available by a static agent; dynamic registration then adds further sessions to its running process. To register a process as well, see [command-backed registration](#command-backed-registration-dedicated-process).

The intent (runtime, cwd, configuration fingerprint) is created atomically before `session/new`, so duplicate or concurrent registrations of an ID conflict without creating a second session, and the native session ID is committed before any work is accepted. A failure or crash between the RPC and the commit leaves a blocked record (never retried or replaced); remove it explicitly to start over. Rejected requests (unknown runtime, bad cwd, declared or existing ID) create no session. On restart, dynamic bindings are revalidated against the same runtime declaration, fingerprint and cwd and restored with `session/load`; a missing runtime declaration refuses startup, an unsupported or failed load leaves the agent unavailable. Startup is fail-fast per daemon, not per agent: a dynamic binding whose workspace was deleted or whose runtime declaration is gone aborts startup (nothing is discarded or replayed). Remedy: restore the directory/runtime, or remove the agent with `agentiplex agents remove ID` on a daemon that can still start (resolve its pending work first), then restart.

`agentiplex agents remove ID` follows the usual pending-work and collection guards and is refused while the session is still being created. It deletes only the registry record: the native conversation is not deleted, other sessions in the shared runtime process are untouched, and a removed dynamic binding stays removed after restart. A statically declared agent that is removed is provisioned again (new conversation) when the daemon restarts with its declaration; dynamic bindings are never declared and so never come back. Descriptive metadata (#103) is not set through registration.

## Command-backed registration (dedicated process)

A first ACP agent needs neither a `runtimes:` block nor a static agent. With the daemon owner's opt-in, the operator registers an installed ACP executable together with its workspace:

```bash
agentiplex register developer acp --cwd /workspace/developer -- opencode acp
```

Everything after `--` is the exact argv: no shell, no expansion, flags preserved. The executable is resolved (like any command) and `--cwd` must be an existing absolute directory, both **on the daemon host**. REST: `POST /api/v1/agents` with `{"id","protocol":"acp","cwd","command":["opencode","acp"]}`; `command` is mutually exclusive with `runtime`, `url`, `host` and `chat`. No environment values or secrets can be sent: configure model and authentication in the workspace's native configuration (static `runtimes:` keep `pass_env`). Use the existing `agents list/get`, `send`, `discover` and `agents remove ID`; there are no runtime CRUD commands.

**Opt-in and trust boundary.** Disabled by default. The daemon owner enables it with `registry.allow_command_registration: true` (`AGENTIPLEX_REGISTRY_ALLOW_COMMAND_REGISTRATION`). The daemon refuses to start with it unless the operator credential is configured (authenticated TLS) or the listener is a literal loopback address; an unauthenticated `--trusted-network` listener is rejected. Requests are only served for the operator credential (agent, viewer and delegated MCP callers are denied and MCP cannot start processes), and a disabled daemon answers HTTP 403 without starting anything. Enabling it grants **every holder of the operator credential (or, in loopback mode, every local process that can reach the port) the authority to execute programs as the daemon OS user**. It is not an OS sandbox. Requires Linux and embedded JetStream with synchronous writes, validated at startup.

**Lifecycle.** Each registration owns exactly one child process and one session, started directly with a private persistent HOME and the minimal environment. Its runtime ID is `cmd.<agent>` (static runtime IDs cannot contain a dot, so they never collide) and sessions cannot be attached to it. The registry record stores the resolved absolute executable plus arguments, the canonical cwd and a configuration fingerprint. The blocked intent is written (fsynced) before any process or `session/new`. If the process cannot start or initialize, it is reaped, nothing exists natively and the ID is released. If `session/new` fails or its outcome is unknown, the child is stopped and reaped and the blocked intent stays; nothing is retried or replaced. Remove it explicitly to start over. Concurrent registrations of one ID conflict before any spawn.

**Restart.** The daemon (again with the opt-in) restores the exact stored command, HOME and native session (`session/load`) before workers start, never re-resolving the executable from `PATH` and never creating a replacement session or replaying a turn; blocked or quarantined entries start no child. Startup is fail-fast: without the opt-in, or when the stored executable or workspace is missing or no longer permitted, or its fingerprint no longer matches, the daemon refuses to start and reports which agent. Recover by restoring the executable/directory (or re-enabling the opt-in); to drop a registration, start a daemon where the problem is fixed and run `agents remove ID`. There is no automatic respawn: if a child dies the agent becomes unavailable until the daemon restarts.

**Removal.** `agents remove ID` uses the usual pending-work and collection guards, deletes the record durably and only then stops and reaps that agent's own child; a crash in between cannot resurrect it (the child dies with the daemon). The native conversation under the private HOME is retained, not deleted. Direct-child ownership is not process-tree isolation: see the cgroup note above.

## Authenticated collaboration (trusted local actors)

The native ACP actor test uses existing HTTPS MCP authentication, one distinct agent token per directory and the runtime's native configuration. No new identity protocol or collaboration tool is needed. See [discussion-team native ACP notes](../examples/discussion-team/ACP.md). The runtime is not an OS sandbox; file-based credentials are not protected from a malicious same-user process. The real actor-owned acceptance test is the gate for this configuration, not the earlier marker-recall test.

The [mixed-team acceptance](../examples/mixed-team/README.md) also verifies a
native ACP developer exchanging authenticated handovers with independent A2A
and AHP actors. Provider selection in the optional live test occurs before
activation only; it is not a production fallback feature.

## Declared discovery metadata

Managed ACP agents have no native card. Declare an optional `description` and `skills` (`id`, optional `name` defaulting to `id`, optional `tags`) on the registry entry so `discover --skill/--tag`, `agents list/get`, REST and MCP find them:

```yaml
    lead: {runtime: local, cwd: /workspace/lead, description: "Reviews diffs", skills: [{id: review, name: Review, tags: [go, security]}]}
```

The declaration is stored beside, not over, the adapter-resolved metadata and overlaid on read: refresh, health probes, restart and session load never overwrite it. Editing or removing it (or dropping the agent from the YAML) and restarting only rewrites that stored declaration (removal restores the adapter's description/skills); the native session/chat, capacity key, fingerprint and queued or accepted work are untouched and nothing is replayed. Empty/padded/duplicate skill IDs or tags, blank descriptions, skill IDs/names/tags over 128 characters, descriptions over 1024 characters, unknown fields and any declaration on an A2A (`url`) agent are rejected at startup; A2A cards stay authoritative and the A2A AI Catalog is unchanged.
