# AGENTS.md

## Purpose
Agentiplex is lightweight Go middleware for agent collaboration: discovery, durable
delivery (NATS JetStream), shared state, and a dashboard. It is model- and
framework-agnostic and never decides what agents do. Product docs live in `README.md`
and `docs/` (start with `docs/ARCH.md`); do not duplicate them here.

## Layout
- `core/`: public Go collaboration library and its unit tests. `cmd/`: `agentiplex` CLI and `agentiplexd` daemon.
- `internal/`: adapters, api, catalog, cli, daemon, dashboard, nats, security, simagent.
- `deploy/`: sample daemon configuration, Helm and systemd assets.
- `examples/`: operator-side demos, outside the core. Do not add example logic to the core.
- `tests/integration/`: integration tests; `tests/examples/`: example validation.

## Early-stage simplification
Agentiplex is pre-1.0. Breaking changes to its own APIs, configuration, storage
formats and tools, removal of obsolete features, and refactoring are explicitly
allowed when they reduce complexity.

- Prefer replacing inadequate mechanisms over maintaining parallel implementations.
- Do not add backward-compatibility layers, migration machinery or speculative
  abstractions without a demonstrated requirement.
- Preserve A2A/MCP standards interoperability, security and durable-work safety.
  Document breaking changes; drain or reconcile outstanding work before any
  explicit disposable-data reset. Never silently discard or replay work.
- Make net complexity reduction part of the definition of done: identify removed
  code paths, state, configuration and dependencies; justify unavoidable
  additions with concrete evidence. Do not optimize for line count alone.
- Defer future capabilities until demonstrated need warrants separate
  prioritization. A foreseeable future need is not a reason to implement it now.

## Workflow
- Use the Makefile: `make build`, `make test`, `make lint`, `make check`. Run `make check` before finishing.
- Keep it simple (KISS/DRY). Keep example launchers in their example directories, with shared example-only helpers under `examples/`; use the native CLI for submission. Reserve root Makefile targets for common development, verification and deployment tasks.
- Never present a specific example or agent runtime (e.g. OpenCode) as a major feature of Agentiplex. Keep them loosely coupled from the core and confined to `examples/`.
- Design for day-long durability (`docs/ARCH.md` section 5.5): the durable record is the source of truth, connections are disposable views, waits are re-attachable and event-driven, and no accepted work has a server-imposed wall-clock limit. Do not add timeout env vars or caps for waiting; prefer re-attach by stable, explicit request ID. A new wait or notification must survive a connection drop and a daemon restart, including an unclean one (SIGKILL, host crash): restarting the middleware must continue the team where it stopped, and acknowledged writes must be fsynced.
- Keep docs in `docs/` current; link them from the README instead of expanding it.

## Disposable release experiments

For exploratory middleware validation (including ChatGPT sessions with a GitHub
connector and a local execution sandbox), prefer released binaries over rebuilding
Go or adding CI workflows.

- Identify the release tag and matching commit. Use its release archive, or find
  the matching successful release workflow's `release-artifacts` artifact (not an
  unrelated PR's dry run). The GitHub connector can download the workflow artifact
  as a file in the sandbox even when direct GitHub downloads are unavailable.
  For native OpenCode ACP experiments on Linux amd64, the same release run
  also attempts to retain `opencode-v2.4.1-linux-amd64` separately. Download
  it through the connector, verify its upstream archive against the included
  `SHA256SUMS`, extract into the temporary experiment directory, and check
  `opencode --version` and `opencode acp --help`. Use the absolute executable
  path in the runtime declaration. This optional artifact follows the examples'
  pinned OpenCode version and is not part of Agentiplex's published release,
  image, or dependencies. Its job can fail independently of publishing, and
  older or expired artifacts may be unavailable. Installation does not grant
  outbound network access or model credentials; report inference separately.
- Check the actual mounted file path, OS/architecture and free disk space. Extract
  the matching archive and `SHA256SUMS` into a temporary directory, verify the
  archive checksum, unpack it and run both binaries with `--version`. Read the
  packaged `config.example.yaml` and CLI help for the selected release.
- Use isolated temporary storage, loopback ports and the embedded broker.
  Small disposable Python standard-library A2A fixtures are sufficient for
  deterministic messaging, concurrency and failure-injection experiments.
  Use real inference separately when testing agent reasoning.
- For provider-independent ACP validation, use the released OpenCode binary with
  a local scripted OpenAI-compatible model endpoint (see
  `tests/examples/acp_identity_model_linux_test.go`). Verify dynamic command
  registration, completed delivery records, model invocation counts, session
  restoration after SIGKILL, and process cleanup. This exercises the real native
  runtime without external credentials; it does not validate autonomous reasoning.
- Check actual delivery/state records and endpoint invocation counts; distinguish
  fixture behavior, source inspection, CI results and local execution. Report
  only observed results, test bounds, release version and blockers. Do not claim
  runtime verification without execution output. Shut down processes and remove
  temporary test storage, including on failure.
- Keep exploratory scripts outside the repository. Use a throwaway GitHub Actions
  workflow only if local execution is blocked; add focused permanent regression
  tests only for established guarantees. For documentation-only changes, review
  the diff; report if `make check` could not be run locally and rely on normal CI
  for repository checks.

For runtime collaboration guidance, see
[`docs/COLLABORATION.md` — Recoverable collaboration](docs/COLLABORATION.md#recoverable-collaboration).

## Inference for testing
The owner allows inference (real model calls) for testing and validation, including the real-agent examples. Do not ask for permission before using it; keep runs bounded and report what was run.

## Examples
Real-agent examples (`examples/repository-team`, `autonomous-team`) start full-access OpenCode
agents. Running them for testing is allowed without asking; read `examples/README.md` first
(setup, private-repo handling, known flaky startup, operating tips).

## Lessons Learned
- 2026-11-27: Pitfall: `gh issue view N --comments` omits the issue body, so a first read missed the specs. Prevention rule/countermeasure: always also fetch `--json body -q .body`, and pass both to subagents.
- 2026-11-27: Pitfall: Fresh git worktrees lack gitignored generated assets (dashboard), so subagent builds/tests failed confusingly. Prevention: run `make dashboard-assets` first in every new worktree.
- 2026-11-27: Pitfall: Embedded JetStream refuses to start when free disk is below its bucket reservations (~560 MB), with an opaque error. Prevention: check `df` before E2E; use `TMPDIR=/dev/shm` when `/` is nearly full.
- 2026-12-07: Pitfall: A new env-gated live test (`AGENTIPLEX_LIVE_AHP=1`) passed locally but its CI workflow's `-run` regex did not include it, so CI would silently skip it. Prevention: when adding a gated test, grep `.github/workflows` for its sibling's name and extend the selector.
- 2026-12-21: Pitfall: `make fmt` runs `gofmt -w` repo-wide and rewrites ~115 unrelated Go files; the OpenCode gateway also rejects policy files under group-writable ancestors (`.worktrees`, `/tmp/opencode`). Prevention: gofmt only your own files; run live examples from a private `/dev/shm` copy.
- 2026-12-21: Pitfall: Live-test failures were blamed on "model flakiness" for days; real causes were hard-coded deadlines (README 12m plus a duplicate in the harness) and a verifier requiring a `pm` note no prompt requested. Prevention: compare timings with the last green run and diff verifier requirements against prompts before rerunning.
- 2026-12-22: Pitfall: Widening an accepted input (plain text became a valid objective) silently broke older negative tests that used that input as their "invalid" case, found only by the full slow suite. Prevention: when widening accepted inputs, grep tests for the old invalid fixture first and switch them to inputs that stay invalid.
