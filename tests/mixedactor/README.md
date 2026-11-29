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
developer uses native OpenCode's opencode/big-pickle. The independent A2A
architect adds only a bounded model-driven tool loop with actual discovered
MCP schemas. Models choose calls; the observer never executes them. The
disposable role prompts require the same exact receipt/state/turn contract.
This demonstrates real model tool use and handovers, not general reasoning
quality or an unconstrained autonomous software-engineering team.

Before starting the team, run the existing Kilo tool round-trip probe and
a separate native OpenCode prompt with no MCP endpoint or credentials.
Only a confirmed initial HTTP 429 or exact structured ACP quota/rate-limit
failure is eligible for an explicit NOT VERIFIED skip. All post-activation
errors fail, including rate limits, with no test-level retry or provider
fallback. No production changes. The mandatory deterministic job remains
unchanged; the live job is temporarily enabled on this PR branch to obtain
evidence and is intended to be manual-only thereafter.

Initial real-model acceptance pending CI. Kilo and OpenCode free-tier
availability is not guaranteed. Synthetic inputs only.
