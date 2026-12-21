# CI workflows

The Actions sidebar uses the following categories. Workflow filenames and existing job IDs remain stable so links, badges and branch protection are not accidentally broken.

| Workflow | Category | Coverage | Trigger / local equivalent |
| --- | --- | --- | --- |
| [Checks](../.github/workflows/ci.yaml) | Required, provider-free | Build, formatting, unit/race tests, integration, example configuration and durable continuation regressions | PR / main; `make check`, `make examples-check`, `make contract-check` |
| [Examples / Live / Three-agent quickstart](../.github/workflows/discussion-quickstart.yaml) | Live examples | README setup, ordinary discussion, native until-done and actor-owned read-only contracts | Relevant PR / main / manual |
| [Examples / Live / Hybrid autonomous team](../.github/workflows/live-opencode.yaml) | Live examples | Shared provisioning and autonomous hybrid collaboration | Relevant PR / main / manual; `make live-check` |
| [Examples / Live / Repository engineering team](../.github/workflows/repository-team-live.yaml) | Live examples | Five real agents on synthetic repositories; docs, defect, integration and contract scenarios | Relevant PR / manual |
| [Examples / Live / Native ACP](../.github/workflows/native-acp-live.yaml) | Native ACP | Real session recall and authenticated scripted collaboration | Relevant PR / main / manual |
| [Examples / Live / Native AHP](../.github/workflows/native-ahp-live.yaml) | Native AHP | Interop, daemon/fault recovery, scripted Pi MCP collaboration; optional real Pi inference | Relevant PR / main; live inference manual-only |
| [Examples / Live / Mixed Protocol](../.github/workflows/mixed-protocol-live.yaml) | Mixed execution | Mandatory deterministic authenticated A2A/ACP/AHP contract; optional real-model contract | Relevant PR / main; live inference manual-only |
| [Examples / Live / Distributed discussion](../.github/workflows/distributed-discussion.yaml) | Manual experiment | Existing actor-owned contract on independent GitHub-hosted A2A agents; free inference and authenticated MCP | Manual only; [reproduction guide](../examples/discussion-team/README.md#distributed-discussion-manual-experiment) |
| [Examples / Live / Public A2A](../.github/workflows/public-a2a.yaml) | External interoperability | Public Heym card discovery and durable A2A request/reply; evidence artifacts | Manual / example-specific PR; [local example](../examples/public-a2a/README.md) |
| [Release](../.github/workflows/release.yaml) | Publication | Tagged, checked native binaries, Helm packages, OCI image and GitHub release | Version tags only |

Use `Examples / Live / <scenario>` for example workflows. Deterministic regressions remain mandatory in Checks or their dedicated workflow, never behind model availability. Do not rename required status contexts (including Checks / test) without coordinating repository protection rules.

## Merge gates and live evidence

Only the deterministic, provider-free jobs (Checks and the dedicated deterministic workflows) gate merges. Live-inference jobs are evidence: a red live job must be triaged (infrastructure, provider or model), and a `NOT VERIFIED (model-noncompliance)` skip is reported as NOT VERIFIED, never as live acceptance.

When a live test fails because the free model did not follow instructions although Agentiplex demonstrably worked, the verifier returns an `agentMiss` (`tests/examples/model_outcome_test.go`). `liveTeam.finish` collects the failure diagnostics once and, only if the product is proven healthy, prints `NOT VERIFIED (model-noncompliance): <reason>` plus a `::warning title=NOT VERIFIED::` annotation (and a `$GITHUB_STEP_SUMMARY` entry), exports the diagnostics, and skips the test so the job exits 0 as SKIP. The live workflows upload the diagnostics artifact on `always()` (no file is not an error), so NOT VERIFIED runs keep their evidence.

- Qualifies (content-level misses only): missing or empty notes, findings or evidence content; missing implementer, reviewer or worker results; the agents rewriting the guarded objective or checklist value; a contract the model never resolved (no resolution or fewer than two turns); invalid agent-written JSON or Markdown contract; an actor-owned contract stall at the observer deadline or an ownership violation; a produced patch or README that fails the scenario's checks, including an independent `go test` failing with exit 1 and a `--- FAIL` line; an until-done CLI exit with the durable delivery `input-required` and `continuation deadline exhausted`.
- Healthy product required (positive evidence): at least one delivery, every delivery `completed`, with only two exceptions: an exhausted until-done root that has at least one completed turn, and at most one delivery `accepted` whose downstream task is still `working` (slow runtime). Any queued, submitted, canceled, rejected, failed, uncertain, auth-required or lost delivery, an exited ready process, a gateway retirement diagnostic, ACP/gateway error detail or a diagnostics collection error keeps the failure hard.
- Always hard, even next to a model miss: delivery count, ID, duplicate, extra-activation and outstanding-work invariants; until-done record shape (target, text, options, empty result); CLI output checks such as the printed verdict; transport, HTTP and state-lookup errors (only a never-written state, HTTP 404, counts as an omission); deleted state, revision-only changes and revision regressions; watcher stream errors and the missing-checkpoint timeout; verification-command infrastructure errors (timeouts, missing toolchain, download failures); readiness, registration and reattachment checks; the ACP and distributed live tests (no diagnostics context); all provider-free tests.
- Provider quota/rate-limit handling is separate and unchanged.

To re-run, use the workflow's manual trigger or the local command in its job (for example `go test -count=1 -v ./tests/examples -run '^TestLiveTeam$' -args -live discussion`); runs use fresh disposable state.

## Contract verification

`make contract-check` exercises native until-done lifecycle tests with the real embedded broker and deterministic A2A agents, independent of model availability.

All OpenCode-based real-inference workflows (quickstart, native ACP, repository
engineering, hybrid autonomous, distributed discussion and the mixed ACP actor)
share `tests/mixedactor/free-provider.sh`. Before admitting work, CI uses the same
isolated native ACP probe: prefer OpenCode `big-pickle`, try anonymous Kilo
`nvidia/nemotron-3.5-super-vl:free` only after a structured quota or rate-limit
result. If neither eligible probe succeeds, the run fails as NOT VERIFIED
before starting the team. The selected provider stays fixed for the entire
run; later runtime or acceptance failures are not retried or skipped. The
quickstart executes the original README commands with the selected model
in its disposable workspace; the committed configuration remains OpenCode.
Both native ACP live tests use the same selected model configuration, including
across runtime restart. The scripted native ACP identity test remains independent
of any external provider. Repository and hybrid jobs apply only the selected
model/provider to their private workspace configurations. The mixed live
harness shares selection while retaining its pre-existing explicit NOT VERIFIED
skip on both confirmed limits; its A2A architect and native Pi reviewer still
require the separate Kilo tool round-trip probe. Standalone native Pi/AHP uses
Kilo directly, not OpenCode, and retains its own probe.

From the repository root, with the pinned OpenCode runtime, Go and jq:
```sh
provider=$(bash tests/mixedactor/free-provider.sh select)
bash tests/mixedactor/free-provider.sh configure "$provider" examples/discussion-team/workspace/opencode.json > /tmp/selected-opencode.json
```
The script prints the selected provider to stdout, probe diagnostics to stderr,
and a `provider` output when invoked in Actions. Exit 75 means both isolated
native probes confirmed quota/rate limits; other failures do not select a
fallback. Configuration output is separate from the input; never redirect
onto the same file. Use only a disposable workspace and synthetic inputs.

The three-agent quickstart also runs the documented until-done command with the same three agents, checks a recorded incomplete checkpoint and distinct revised review evidence, then checks explicit resolution. No inactivity nudge or orchestration script is required.

The repository engineering team live matrix includes `contract`. It executes the README's actual approval and native send commands with five native-role agents, observes the first failed-verification checkpoint, guards the approved checklist and objective in the test observer, requires distinct owner evidence and multiple completed PM activations without inactivity nudging, then independently verifies the actual patch. The executable workers have no MCP exceptions; the read-only coordinator delegates with blocking ask only. A second invocation must not schedule more work after closure. It uses synthetic inputs and the same credential-free runtime as the other live examples; it is not deterministic and provider availability can affect the outcome.

For commands and operational limits, see [contract-driven mode](../examples/repository-team/README.md#contract-driven-mode-opt-in).

## Native mixed protocol verification

Run `bash tests/ahpinterop/ahpd.sh mixed` for the provider-free gate; run
`bash tests/ahpinterop/ahpd.sh mixed-live` for optional real inference.
See the [quickstart](../examples/mixed-team/README.md). Initial confirmed
provider limits can produce an explicit NOT VERIFIED skip before activation;
post-activation failures fail. A green workflow containing a skipped live
job is not live acceptance. The November 30 successful live run is linked
in the quickstart; it is not a reliability guarantee.

## Live runtime failures

A successful gateway preflight/readiness check is not a guarantee of inference
availability. If a previously ready local runtime permanently exits during
collaboration, the live observer detaches its waiting CLI and fails immediately;
failed startup attempts that were safely retried do not count as runtime exits.
The diagnostic artifact records process readiness, exit time/status, bounded
log tail, and any recognized gateway retirement diagnostic. A generic ACP
JSON-RPC error code (such as -32603) does not identify a provider quota failure.
Inspect the durable deliveries before any retry: the observer never cancels,
replays or restarts accepted work. CI reruns use fresh disposable state.

For synthetic repository docs/defect failures, the CI observer temporarily
forwards loopback MCP through a test-only HTTP boundary and records only
allowlisted note topic/attempt/outcome counters. It does not publish notes,
modify tool responses, record arguments or reasoning, or infer actor identity
from a topic. This diagnostic separates absent calls from observed tool errors;
acceptance still requires the original durable notes and workspace checks.

## Repeated-run comparison (manual)

The free-versus-contract repeat-run procedure ([COMPARISON.md](../examples/contract-engineering/COMPARISON.md)) is manual
and not a required gate. Only its aggregation helper has provider-free tests (`TestRunSummary*` in `tests/examples`,
run by `make examples-check` and the required Checks workflow); live outcomes are evidence, not CI results.
