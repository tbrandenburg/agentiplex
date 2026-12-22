# Agentiplex

![Agentiplex — the communication layer for autonomous AI agent teams](docs/assets/agentiplex-social-preview.jpg)

**Bring your own agents. Build your own organization.**

[![Checks](https://github.com/tbrandenburg/agentiplex/actions/workflows/ci.yaml/badge.svg?branch=main)](https://github.com/tbrandenburg/agentiplex/actions/workflows/ci.yaml)
[![Live hybrid team](https://github.com/tbrandenburg/agentiplex/actions/workflows/live-opencode.yaml/badge.svg?branch=main)](https://github.com/tbrandenburg/agentiplex/actions/workflows/live-opencode.yaml)
[![Release](https://img.shields.io/github/v/release/tbrandenburg/agentiplex)](https://github.com/tbrandenburg/agentiplex/releases)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**The communication layer for autonomous AI agent teams.**

Connect independent agents across runtimes and machines. Agentiplex is lightweight,
self-hosted, open-source middleware for agent discovery, durable messaging, shared
state and collaboration. Agents own their reasoning and workflows; Agentiplex
keeps their communication and progress recoverable.

Works with native A2A endpoints, managed ACP sessions, external AHP chats and MCP
collaboration tools. No prescribed model or workflow engine.

[Try interactive demo](https://tbrandenburg.github.io/agentiplex/) · [Run locally](#quick-start) · [Contract collaboration](#contract-driven-collaboration) · [Examples](#examples) · [Architecture](#architecture) · [Deploy](#installation-and-deployment) · [Docs](#documentation)

[![Watch the illustrative Agentiplex collaboration story](https://tbrandenburg.github.io/agentiplex/marketing-replay.gif)](https://tbrandenburg.github.io/agentiplex/)

*Interactive, browser-only illustration of agent discovery, durable delivery, pool assignment and restart recovery. No installation or API key. [Watch the MP4](https://tbrandenburg.github.io/agentiplex/marketing-replay.mp4) · [Run the real simulated team](#quick-start).*

![Agentiplex architecture: one durable core, native A2A, ACP and AHP execution, and authenticated MCP collaboration](docs/assets/architecture.svg)

*Example: an A2A architect, an ACP developer and an AHP reviewer collaborate through one daemon, using authenticated MCP tools and durable shared state.*
[Run this mixed-protocol team](examples/mixed-team/README.md).

## Why Agentiplex?

Use Agentiplex when independently running agents need to discover each other,
coordinate work across sessions and recover from interruptions — without replacing
their existing runtimes.

| If you need… | Use… |
| --- | --- |
| Model calls, tools and agent reasoning | Your existing agent runtime or framework |
| A predefined workflow or DAG | A workflow engine, optionally alongside Agentiplex |
| Durable agent-to-agent communication and shared state | Agentiplex |

A message broker alone provides transport and storage; Agentiplex builds agent
registration, skill discovery, delivery receipts, worker pools and collaboration
tools on top of NATS JetStream. See [architecture](docs/ARCH.md) and
[delivery semantics](docs/COLLABORATION.md).

**One small CLI. No prescribed workflow, model or agent runtime.**

```sh
agentiplex discover --skill architecture
agentiplex send architect "Review requirement 42" --wait
agentiplex messages list
```

The CLI generates an idempotency key for each new submission. Reuse the key printed
on stderr with `--idempotency-key` to retry the same operation; use `messages wait ID`
to reconnect to admitted work. [Retry semantics](docs/COLLABORATION.md#cli).

With registered agents, configured groups and pools, you can also:

```sh
agentiplex broadcast engineering "Contract updated"
agentiplex dispatch testers "Verify requirement 42"
agentiplex state watch engineering
```

- **Connect:** agent discovery, AI Catalog, A2A and MCP.
- **Collaborate:** durable direct messages, broadcasts, worker pools and follow-through.
- **Share:** persistent notes and revision-checked shared state.
- **Observe:** delivery receipts, agent health and a live dashboard.

Agents own reasoning, models, tools and workspaces. Agentiplex owns the
communication and persistence. See the [design mindset](docs/ARCH.md#design-mindset-enable-without-prescribing)
and [collaboration primitives](docs/COLLABORATION.md).

## Quick start

Start with a six-agent simulated team — no model, API key or provider account.
Choose either the native demo or the existing secure Docker Compose demo.

### Simulated team (no model or API key)

Start six deterministic A2A agents and the dashboard in three lines.

```sh
git clone https://github.com/tbrandenburg/agentiplex.git
cd agentiplex
make demo-team
```

Open [the dashboard](http://127.0.0.1:18080/ui/). Try direct messages, broadcast,
pool dispatch, offline delivery and restart recovery. Ctrl-C stops the demo;
`make demo-check` runs it noninteractively.
Requires Git, Go 1.26+, GNU Make, Bash, curl, jq and Node/npm.
[Demo guide](docs/DEMO.md).

### Docker Compose (no local Go or Node installation)

From the cloned repository, with Docker Compose v2, Make, Bash and OpenSSL:

```sh
make compose-up
```

This builds the demo images and starts six simulated agents, Agentiplex and
persistent NATS JetStream on an isolated network. Open the dashboard at
[https://localhost:18443/ui/](https://localhost:18443/ui/).
The first build downloads dependencies. Follow the [container demo guide](docs/DEMO.md#container-team)
for explicit CA trust, viewer credentials, sending a message from the container,
and cleanup. `make compose-down` stops the team and retains its data.

> [!IMPORTANT]
> Run local examples only on loopback in a trusted, disposable environment.
> Use public or synthetic inputs with the free model. Read-only gateway policies
> are not OS sandboxes. For network deployment use [authenticated TLS and approved origins](docs/DEPLOYMENT.md).

### Three real agents

[![Live three-agent quickstart](https://github.com/tbrandenburg/agentiplex/actions/workflows/discussion-quickstart.yaml/badge.svg?branch=main)](https://github.com/tbrandenburg/agentiplex/actions/workflows/discussion-quickstart.yaml)

A **lead, expert and critic** discuss a topic using native
[OpenCode A2A gateways](https://github.com/tbrandenburg/opencode-a2a-lite).
No launcher or orchestration code. The live CI test executes these exact commands.

<!-- discussion-quickstart:start -->
**Setup once.** On Linux with Git, Go 1.26+, Make, Bash, curl, Node 22+ and
Bun 1.4.4, clone this repository and run from its root. Install the two binaries
into `/usr/local/bin` (once; no PATH changes per terminal):

```sh
make build && sudo make install
npm install --global @opencode/cli@2.4.1 @tbrandenburg/opencode-a2a-lite@0.10.6
```

Use the prepared [example directory](examples/discussion-team/) directly. In each terminal, from the checkout root:

```sh
cd examples/discussion-team
```

**Start.** Run the daemon in one terminal and wait for its ready log.
State is stored in the user's standard state directory, outside the checkout:

```sh
agentiplexd --mcp
```

By default, storage is `$XDG_STATE_HOME/agentiplex` or `~/.local/state/agentiplex`.
Use `--storage` with a fresh path for a separate discussion; do not reuse unrelated work.
[Storage and upgrade notes](docs/DEPLOYMENT.md#daemon-storage).

Run one gateway command per other terminal, and wait for all three ready URLs:

```sh
opencode-a2a-lite --name lead --port 8001 --workspace workspace --system-prompt-file roles/lead.md --policy-file policies/coordinator.json --no-env
opencode-a2a-lite --name expert --port 8002 --workspace workspace --system-prompt-file roles/expert.md --policy-file policies/reader.json --no-env
opencode-a2a-lite --name critic --port 8003 --workspace workspace --system-prompt-file roles/critic.md --policy-file policies/reader.json --no-env
```

**Discuss.** From another terminal in the same example directory:

```sh
agentiplex register lead http://127.0.0.1:8001
agentiplex register expert http://127.0.0.1:8002
agentiplex register critic http://127.0.0.1:8003
agentiplex send lead "Should we use event sourcing?" --wait
agentiplex notes list discussion
```
<!-- discussion-quickstart:end -->

The lead returns a verdict, and notes show the shared findings.
Open [the dashboard](http://127.0.0.1:8080/ui/).
Ctrl-C detaches a waiting CLI or stops a foreground gateway/daemon;
`agentiplex messages wait DELIVERY_ID` reattaches to durable work.
Use free ports 8080 and 8001–8003 and a trusted, disposable checkout with
operator-owned, non-shared-writable policy paths outside the agent workspace. [Operating notes and verification](examples/discussion-team/README.md).

### Contract-driven collaboration

**Specify what must become true, not every step to get there.**
Use the same three running agents and example directory after outstanding deliveries settle.
Review the [decision contract](examples/discussion-team/contract.md) first.

<!-- discussion-contract:start -->
```sh
agentiplex send lead --file contract.md --until-done --max-turns 6 --timeout 20m --wait
```
<!-- discussion-contract:end -->

Agentiplex reactivates the lead across completed turns until it explicitly resolves
the objective and known work settles, or intervention is needed.
Progress survives CLI disconnect and daemon restart with the same storage.
No runner or inactivity nudge is needed.

Watch with `agentiplex state watch discussion-contract` or
`agentiplex messages list`. Use a dedicated, initially idle daemon with one
open until-done request. [Lifecycle and limits](docs/COLLABORATION.md#durable-follow-through-until-done).

### Actor-owned contract (direct handovers)

**A living Markdown checklist becomes the team's shared source of truth.**
The expert owns draft criteria, the critic owns review, the lead owns acceptance.
Actors work on unchecked boxes, record evidence, and pass responsibility directly
to the next actor. No permanent coordinator, workflow engine or new middleware mode.

With the same three running agents and no outstanding deliveries, review the
[approved objective](examples/discussion-team/objective-actors.md) and
[living Markdown template](examples/discussion-team/contract-actors.md).

<!-- discussion-actors:start -->
```sh
agentiplex state put discussion-actors objective --file objective-actors.md --revision 0
agentiplex state put discussion-actors contract --file contract-actors.md --revision 0
agentiplex send lead --file objective-actors.md --wait
```
<!-- discussion-actors:end -->

Watch the living document:

```sh
agentiplex state watch discussion-actors
```

The initial `--wait` observes only the first delivery. Overall completion means
all five boxes checked, `Status: done`, and all deliveries completed.
The local template stays unchanged; the living document is in shared state.

#### Actual observed contract progression

Three real agents completed this contract in about two minutes in the
[successful live CI run](https://github.com/tbrandenburg/agentiplex/actions/runs/46176104788).
These are actual observed revisions, not a scripted sequence.

| Revision | Responsibility | Observed outcome | Acceptance checklist | Progress |
| ---: | --- | --- | --- | ---: |
| 13 | Lead → Expert | Initial assignment | ⬜ ⬜ ⬜ ⬜ ⬜ | 0/5 |
| 14 | Expert → Critic | Initial draft | ✅ ✅ ⬜ ⬜ ⬜ | 2/5 |
| 16 | Critic → Expert | Rejected: missing recovery | ✅ ✅ ⬜ ⬜ ⬜ | 2/5 |
| 18 | Expert → Critic | Recovery evidence added | ✅ ✅ ✅ ⬜ ⬜ | 3/5 |
| 20 | Critic → Lead | Independent acceptance | ✅ ✅ ✅ ✅ ⬜ | 4/5 |
| 21 | Lead | Contract closed | ✅ ✅ ✅ ✅ ✅ | **5/5** |

Checkbox order: architecture comparison, consistency, failure recovery,
independent review, final acceptance.

The first draft deliberately omitted recovery. The critic rejected it, the
expert corrected it, and the critic accepted draft v2. The lead closed with
all five boxes checked. CI logs include the final Markdown and verify the
actual handovers and delivery receipts.

The contract determines whether work is done; the agents choose the next
action within its constraints. State updates and message admission are separate
operations, so a crash between them can stall a handover.
[Recovery limits and verification](examples/discussion-team/README.md#actor-owned-contract-direct-handovers).

Inspired by [Syspilot's Contract Driven Development](https://github.com/enthali/syspilot/blob/main/docs/methodology.md),
[Building with AI Agents](https://mikkosniemela.com/build-with-agents-2026-10-09)
and [Meta-Engineering Harnesses for AI-Native Software Production](https://arxiv.org/abs/2605.25665).
Conceptual references, not protocol-conformance claims.

### Distributed discussion (GitHub Actions)

![Distributed discussion: one Agentiplex hub and three independent OpenCode runners, with authenticated A2A and MCP over HTTPS, local ACP and four Cloudflare Quick Tunnels](docs/assets/distributed-discussion.svg)

Four GitHub-hosted runners collaborate through one daemon with embedded JetStream;
a fifth runner selects free inference before the team starts. The agents own the
living contract and handovers. No provider account, repository secrets or
subscription required for this public-repository experiment.

Open [Examples / Live / Distributed discussion](https://github.com/tbrandenburg/agentiplex/actions/workflows/distributed-discussion.yaml)
and select **Run workflow** on `main` (or an enabled public fork).
[Successful run](https://github.com/tbrandenburg/agentiplex/actions/runs/47632892863):
all five jobs passed, with authenticated handovers and all five contract criteria
accepted. Cloudflare terminates public TLS; use synthetic data only.
[Setup, verification and limits](examples/discussion-team/README.md#distributed-discussion-manual-experiment).

### Native mixed-protocol team

Run the verified A2A architect, ACP developer and AHP reviewer collaboration
with one daemon and authenticated MCP tools. The deterministic run requires no
model account or API key; optional real inference uses free providers.

[Native mixed-team quickstart](examples/mixed-team/README.md).

### Connect your own agents

With Agentiplex installed as above, start a daemon with embedded NATS and MCP,
then a sample A2A agent in a separate terminal:

```sh
agentiplexd --mcp
```

```sh
make demo-agent
```

```sh
agentiplex register architect http://127.0.0.1:8001
agentiplex send architect "Review requirement 42" --wait
```

Use the same registration command with any existing A2A endpoint. The general grammar is `register ID PROTOCOL BINDING`: `register ID a2a URL` (the two-argument form above is shorthand) or `register ID ahp WSURL --chat ahp-chat:CHAT` for an existing native AHP chat ([NATIVE-AHP.md](docs/NATIVE-AHP.md)), or `register ID acp RUNTIME --cwd DIR` for a new session in an approved running ACP runtime ([ACP.md](docs/ACP.md#dynamic-session-registration)), or, when the daemon owner opted in, `register ID acp --cwd DIR -- COMMAND [ARGS...]` for a dedicated ACP process ([ACP.md](docs/ACP.md#command-backed-registration-dedicated-process)).
Connect MCP hosts to `http://127.0.0.1:8080/mcp`.
[A2A](docs/A2A.md) (plain-text team objectives, streaming, JSON-RPC and HTTP+JSON) · [MCP tools](docs/MCP.md).
Any standard A2A client can submit a team objective; see [Agentilogue and assistant-ui results, CORS/auth prerequisites and quickstart](docs/A2A.md#independent-clients-agentilogue-and-assistant-ui) and the [interface responsibilities](docs/ARCH.md#interface-responsibilities) (A2A, MCP, REST, CLI, outbound protocols, JetStream).

## Examples

| Example | What it demonstrates |
| --- | --- |
| [Distributed discussion](#distributed-discussion-github-actions) | Free, authenticated A2A/MCP collaboration across four independent runners. |
| [Public A2A](examples/public-a2a/README.md) | Discover and query an independent public A2A endpoint (no model account or API key). |
| [Native mixed team](examples/mixed-team/README.md) | A2A, ACP and AHP collaboration, authenticated handovers and restart recovery. |
| [Simulated team](#simulated-team-no-model-or-api-key) | Deterministic communication, persistence and recovery (`make demo-team`). |
| [Three-agent discussion](#three-real-agents) | Real agents, shared notes and a verdict. |
| [Contract-driven collaboration](#contract-driven-collaboration) | Durable continuation until the lead resolves the objective. |
| [Actor-owned contract](#actor-owned-contract-direct-handovers) | Living Markdown, direct handovers and independently reviewed rework. |
| [Autonomous team](examples/autonomous-team/README.md) | Model-driven delegation through A2A and MCP. |
| [Repository team](examples/repository-team/README.md) | Five real agents, one Git worktree, executable verification. |
| [Contract-driven repository team](examples/repository-team/README.md#contract-driven-mode-opt-in) | Living checklist, bounded continuation and independent verification. |
| [Actor-owned issue engineering](examples/contract-engineering/README.md) | Manual experimental issue resolution with actor-owned contract obligations. |

[All examples and safety notes](examples/README.md). Real-agent runs may send
workspace content to model providers and grant shell access.

### Example diagrams

Expand an example to see its execution topology or collaboration lifecycle.
The diagrams use the same light/dark palette as the main architecture graphic.

<details>
<summary>Native mixed-protocol team</summary>

![A2A architect, managed ACP OpenCode developer and existing AHP reviewer share one authenticated Agentiplex daemon; all call MCP.](docs/assets/mixed-team.svg)

Native A2A, ACP and AHP, with authenticated MCP; deterministic and optional real-model runs. [Example instructions](examples/mixed-team/README.md).

</details>

<details>
<summary>Simulated engineering team</summary>

![The demo driver sends work via one local Agentiplex daemon with embedded JetStream to six independent simulated A2A services. A Compose variant uses external persistent NATS and HTTPS.](docs/assets/simulated-team.svg)

Six deterministic services, plus the TLS-secured Docker Compose variant. [Example instructions](docs/DEMO.md).

</details>

<details>
<summary>Three-agent discussion</summary>

![A local daemon delivers A2A tasks to three gateways, each running OpenCode over ACP. MCP carries blocking asks and shared notes.](docs/assets/discussion-team.svg)

Same host, three real OpenCode agents with blocking delegation. [Example instructions](#three-real-agents).

</details>

<details>
<summary>Native until-done collaboration</summary>

![Operator submits a durable request. Agentiplex activates the lead, which asks workers through MCP and receives completed A2A delivery receipts. The lead persists progress, returns, and receives a continuation until explicit resolution and quiescence.](docs/assets/until-done.svg)

Durable continuation, not a workflow engine. Worker results always return through Agentiplex. [Example instructions](#contract-driven-collaboration).

</details>

<details>
<summary>Actor-owned discussion contract</summary>

![Lead, expert and critic share a living Markdown contract on Agentiplex. A2A delivers ordinary messages and MCP handles state and durable submissions. A logical handover trace is shown separately.](docs/assets/actor-owned-discussion.svg)

Living Markdown with direct responsibility transfers and independently reviewed rework. [Example instructions](#actor-owned-contract-direct-handovers).

</details>

<details>
<summary>Hybrid autonomous engineering team</summary>

![Real PM and architect use OpenCode through local A2A gateways and ACP, and four simulated A2A services share the same daemon.](docs/assets/autonomous-team.svg)

Model-driven delegation with two real agents and four simulated workers. [Example instructions](examples/autonomous-team/README.md).

</details>

<details>
<summary>Repository engineering team</summary>

![Five real OpenCode agents use local A2A gateways, ACP and MCP to collaborate on one disposable Git workspace. Developer and tester have full access; the others are read-only by policy.](docs/assets/repository-team.svg)

Real repository changes and independent executable verification; disposable environment required. [Example instructions](examples/repository-team/README.md).

</details>

<details>
<summary>Contract-driven repository team</summary>

![The PM owns a JSON checklist and uses native until-done plus blocking MCP asks to collect actual completed A2A worker receipts. Developer and tester have no MCP access; quality can review via MCP. The architect is registered but not required.](docs/assets/repository-contract.svg)

Evidence-driven continuation with an immutable checklist and distinct owner receipts. [Example instructions](examples/repository-team/README.md#contract-driven-mode-opt-in).

</details>

<details>
<summary>Actor-owned GitHub issue engineering</summary>

![Four agents with inherited OpenCode access work on an approved GitHub issue via A2A, local ACP and MCP state and durable handovers. Only the orchestrator closes the contract; no native continuation or external scheduler.](docs/assets/contract-engineering.svg)

Manual experimental campaign; inherited permissions and the current gateway pin's verification limits are documented in the example. [Example instructions](examples/contract-engineering/README.md).

</details>

## Architecture

**`agentiplexd`** owns the broker-backed registry, queues, shared state and delivery
workers; **`agentiplex`** is a remote HTTP CLI. Independent runtimes execute tasks.
NATS JetStream provides durable messaging and KV storage, embedded or external
(managed ACP currently requires embedded JetStream on Linux).
A2A, ACP and AHP are execution boundaries; MCP exposes collaboration tools,
not another required execution transport.

Built in Go with the [A2A SDK](https://github.com/a2aproject/a2a-go),
[MCP SDK](https://github.com/modelcontextprotocol/go-sdk),
[AI Catalog SDK](https://github.com/Agent-Card/ai-catalog-go) and
[NATS JetStream](https://docs.nats.io/nats-concepts/jetstream).

Durable delivery is not exactly-once external execution: ambiguous outcomes are
visible rather than silently replayed. [Architecture](docs/ARCH.md) ·
[Delivery lifecycle](docs/COLLABORATION.md) · [State](docs/STATE.md).

## Installation and deployment

Download native binaries and Helm packages from [GitHub Releases](https://github.com/tbrandenburg/agentiplex/releases),
or install from source (Linux/macOS):

```sh
make build && sudo make install
```

The install target copies the built CLI and daemon to `/usr/local/bin`.
For a user-managed prefix already on PATH, use `make install PREFIX="$HOME/.local"`
after building. No sudo is needed for a writable prefix.

| Deploy | Guide |
| --- | --- |
| Native daemon, embedded or external NATS | [Deployment](docs/DEPLOYMENT.md) |
| OCI image / secure Docker Compose | [Deployment](docs/DEPLOYMENT.md#compose) · [Compose example](examples/engineering-team/) |
| Agents on other hosts / VPN | [Distributed deployment](docs/DEPLOYMENT.md#distributed-deployment-agents-on-other-hosts) |
| Single-replica Kubernetes | [Helm chart](deploy/helm/agentiplex/) |

Secure mode uses distinct per-agent credentials, caller-scoped delivery access and
idempotency keys, and server-attributed note authors. Shared state is not tenant
isolation. Multiple daemons sharing one namespace are not supported.
[Principal model, migration and security limits](docs/DEPLOYMENT.md).

### Static registry

Declare agents, groups and pools in YAML or register dynamically using the CLI/API.
[Declarative provisioning](docs/DEPLOYMENT.md#static-registry-declarative-provisioning).

## Project status

**Pre-1.0 — MVP stabilization.** See [current releases](https://github.com/tbrandenburg/agentiplex/releases). Native A2A, managed ACP and external AHP execution,
MCP collaboration, durable state, dashboard and single-daemon deployment are
implemented. [Mixed collaboration](examples/mixed-team/README.md) is verified
with deterministic and real-model inference. Distributed ownership, HA and
tenant isolation remain deferred. Agentiplex is not a model runtime,
workflow engine, filesystem sandbox or exactly-once execution system.

## Documentation

| Topic | Guide |
| --- | --- |
| Direction and design | [Requirements](docs/PRD.md) · [Architecture](docs/ARCH.md) |
| Protocols | [A2A](docs/A2A.md) · [ACP](docs/ACP.md) · [AHP](docs/NATIVE-AHP.md) · [MCP](docs/MCP.md) |
| Collaboration | [Messaging, groups and pools](docs/COLLABORATION.md) · [Lifecycle and state](docs/STATE.md) |
| Operations | [Dashboard](docs/DASHBOARD.md) · [Secure deployment](docs/DEPLOYMENT.md) |
| Verification | [Foundation](docs/FOUNDATION.md) · [Demo](docs/DEMO.md) · [CI](docs/CI.md) |
| Maintainers | [Release and packaging](docs/RELEASE.md) |

## Contributing

Open an [issue](https://github.com/tbrandenburg/agentiplex/issues) or
[pull request](https://github.com/tbrandenburg/agentiplex/pulls). For larger changes,
discuss scope and verification first.

```sh
make help
make build
make check
make demo-check
```

The public Go library is `github.com/tbrandenburg/agentiplex/core`.
See [repository layout](docs/ARCH.md#9-repository-layout) and
[CI workflows](docs/CI.md) for focused checks.

## License

[MIT](LICENSE). Third-party notices are retained with their respective components.
