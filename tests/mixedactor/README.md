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

Initial acceptance is pending CI.
