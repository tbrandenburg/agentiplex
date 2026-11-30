# Mixed protocol collaboration contract (PR5b)

Run `bash tests/ahpinterop/ahpd.sh mixed` with Go 1.26, Node 22,
Bun 1.4.4 and OpenCode 2.4.1 on Linux. CI workflow:
Examples / Live / Mixed Protocol.

One Agentiplex daemon, one embedded JetStream, three independently bound
logical actors, three distinct bearer credentials and one authenticated
MCP endpoint. The architect is a small, deterministic, official Go SDK
A2A service; the developer is managed native OpenCode ACP; the reviewer
is an existing externally provisioned ahpd/Pi AHP chat with the verified
native Pi MCP extension. Only the model responses are scripted for ACP
and AHP. The A2A architect makes actual MCP calls as its own actor.
No test observer submits tools on behalf of any actor.

The only initial operator action is a CLI send to architect. The architect
discovers actors, writes the requirement and sends developer; developer
reads the requirement, writes a proposal and sends reviewer; reviewer
reads the proposal, writes a verdict and sends architect; architect reads
the verdict and concludes. All three senders use the same idempotency key;
the architect deliberately retries the same key and checks the same receipt.
The final architect reads its own delivery and verifies a foreign receipt
is rejected by MCP. Independent observer checks all four completed
deliveries, caller identities, protocol bindings, state and native turn
references, then restarts the daemon and retries only the initial operator
key. No redispatch or additional state write is permitted.

No external inference quota, paid provider, new production adapter,
or new Go dependency. This gate establishes deterministic end-to-end
collaboration, not autonomous reasoning quality. Optional real inference
for AHP and ACP remains in their existing workflows. A full real-model
mixed demo is deliberately deferred until this mandatory contract passes;
the A2A architect here is not a real inference actor.

Deterministic acceptance passed in PR #76: job 141395235386, 9.12s, no skips.

## PR5c: optional real-model mixed collaboration

The same contract runs with real inference via
`bash tests/ahpinterop/ahpd.sh mixed-live`. Architect and reviewer use the
fixed anonymous Kilo free model (default nvidia/nemotron-3.5-super-vl:free);
developer uses native OpenCode's opencode/big-pickle first, or the same
explicit free Kilo model if the isolated OpenCode probe confirms a quota
or rate limit. The independent A2A
architect adds only a bounded model-driven tool loop with actual discovered
MCP schemas. Models choose calls; the observer never executes them. The
disposable role prompts require the same exact receipt/state/turn contract.
This demonstrates real model tool use and handovers, not general reasoning
quality or an unconstrained autonomous software-engineering team.

Before starting the team, run the existing Kilo tool round-trip probe
(required for architect and reviewer) and a separate native OpenCode prompt
with no MCP endpoint or credentials. On the exact structured OpenCode
quota/rate-limit outcome, probe Kilo through a fresh native ACP session.
Use the selected native provider configuration unchanged for the developer.
An initial Kilo HTTP 429, or confirmed quota limits in both isolated ACP
probes, is eligible for an explicit NOT VERIFIED skip. Other probe errors
fail; all post-activation errors fail, including rate limits. No retry or
provider switch after team activation. If Kilo is selected all three actors
share its IP-based quota; no additional provider credentials are needed.
No production changes. The mandatory deterministic job runs on relevant
PRs and main pushes; the live job runs only on manual workflow dispatch.

First three live attempts verified Kilo tool calling but skipped on the
isolated OpenCode quota limit (Nov 29 and Nov 30). The pre-activation Kilo alternative subsequently passed end-to-end. Kilo and OpenCode free-tier
availability is not guaranteed. Synthetic inputs only.

First provider-selection attempt (d534ded, job 142073499880): Kilo tool
round trip passed, native OpenCode free model quota limited, native ACP
Kilo probe passed and selected Kilo. The first real A2A architect turn
ended uncertain; only an invalid-response category was available. No
replay or provider switch. Deterministic contract passed (11.87s).
The next run requests a semantically equivalent explicit empty skill
filter rather than empty discovery arguments (the earlier Kilo probe
showed empty-argument instability) and records allowlisted architect
error categories and argument/completion shapes. The precise prior
failure is not yet established; all acceptance checks remain strict.

Second provider-selection attempt (02cb4a2, job 142077131438): both
provider probes behaved as expected, all four exact caller-scoped
deliveries completed, but the independent native reviewer assertion
failed (combined output/cardinality check). Deterministic contract
passed (10.39s). State/restart acceptance was not reached. The pinned
Pi host exposes assistant text before and between tool calls as separate
markdown parts (agent-pi/src/mapping.ts). The real-model contract now
requires exact final acknowledgement after the last native tool part,
allowing intermediate narration only; deterministic and standalone
whole-output checks remain strict. Turn identity, terminal status, one
native turn, no active/queued work, state and restart invariants remain
unchanged. Shape-only diagnostics distinguish remaining output and
cardinality failures. This is a deliberate live transcript assertion
change, not a confirmed explanation of the prior failure.

## Acceptance evidence (November 30, 2026)

Exact test head `9d5a093`: [mixed CI](https://github.com/tbrandenburg/agentiplex/actions/runs/46484543139).
The deterministic contract passed in 9.27s (job 142080466112). The
real-model mixed contract passed in 37.05s, without skips (job
142080466562). Kilo tool round trip passed, OpenCode free-model quota
rejection triggered the isolated native ACP Kilo probe, and Kilo was
selected for the entire run. One operator activation, three authenticated
MCP handovers using the same caller-scoped key, four completed native
deliveries, independent shared-state verification, exact final native AHP
acknowledgement after six tool parts, and stable bindings and receipts
across daemon restart all passed. Intermediate narration was present;
whole-transcript equality was false. No redispatch or provider switch.
All eight general Checks jobs and all required native AHP regression
jobs passed; standalone AHP live inference was intentionally skipped.

This is one successful real-model mixed run, not a statistical reliability
claim. The OpenCode-first branch has not completed a full real-model
mixed run because its free quota was unavailable. The new combined
both-ACP-probes-limited skip path and initial Kilo HTTP 429 path have not
been exercised end-to-end in this variant. The earlier isolated OpenCode
quota skip was verified before the alternative was introduced. The live
scenario uses fixed role instructions and validates receipts, state and
turns; it does not prove general autonomous reasoning quality. All three
actors used the same Kilo free model in the successful run. Live CI is
manual-only; the deterministic gate remains provider-independent.
