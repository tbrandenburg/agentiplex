# Native AHP interoperability (PR4a)

This is a provider-independent test of the official Go client against an
unmodified upstream AHP host, before adding any production adapter.

- Go SDK: github.com/microsoft/agent-host-protocol/clients/go v1.1.0
  (a501ea480fde1adc2675243039cb6195085f4b96).
- Host: microsoft/agent-host-protocol-contrib advanced-workspace-host,
  cfdd74a4b9aa5710d2bee3ebbdac587f7a13f3e5, built with its Cargo.lock.
- Model: upstream deterministic-openai fixture on loopback; no external
  inference, no UI, no A2A gateway.
- Workflow: Examples / Live / Native AHP, job ahp-interop.

The small separate Go test module avoids changing production dependencies
before the protocol proof. Its module checksums are committed from the first CI run; subsequent runs
verify that go mod tidy leaves both manifests unchanged.

The test operator creates two chats in one session; a separate client uses
only those existing chat URIs. The gate requires protocol negotiation,
origin-correlated action echoes, simultaneous independent turns, an external
competing-client rejection, reconnect while observing the original turn IDs,
exact outputs and cardinalities, and a native shell confirmation denied by
the separate operator with no filesystem side effect. Missing evidence fails;
there is no quota skip.

This host is a trusted-loopback sample, not a production authentication
reference. Transport authentication/TLS, provider-resource authentication,
general input requests, ambiguous submission across daemon restart, and
authenticated per-chat MCP are not claimed verified by this test. Test
provisioning must not become production provisioning. No production code,
core abstraction, registry, queue or configuration is changed in PR4a.

Run the exact commands in .github/workflows/native-ahp-live.yaml on a
disposable workspace. Initial protocol evidence: [CI job 141327988788](https://github.com/tbrandenburg/agentiplex/actions/runs/46257068161/job/141327988788)
passed TestNativeAHPInterop in 10.37s with no skips on b82ffb7. The host
negotiated 1.0.0, ran both chats concurrently, rejected a competing start,
recovered exact turns without redispatch, and honored explicit shell denial.
This establishes the trusted-loopback protocol path, not authenticated host
or daemon acceptance. Require fresh CI on the locked manifest.

## PR5a: independent ahpd/Pi inference foundation

The existing Microsoft host gate stays unchanged. Two additional jobs use
the independently published ahpd server with its embedded native Pi backend.
The script pins ahpd server, SDK and Pi plugin 0.16.0-rc.2, Pi coding-agent
and pi-ai 1.7.0, and the unmodified pi-mcp-adapter 7.0.1. Top-level versions
are pinned; the complete transitive npm lock is not retained. The official
Go SDK and production Agentiplex code and dependencies are unchanged.

- ahpd-pi-contract is mandatory on applicable PRs and main pushes. The
  actual ahpd host, native Pi, daemon, CLI, authenticated MCP server and
  existing SDK A2A simulator run against a deterministic local SSE model.
  The fixture only emits model tool requests, never calls MCP. Verify AHP
  1.0.0, exact turn identity and observation after disconnect, four actual
  inference requests, a state write, exactly one reviewer-authenticated
  durable A2A handover and the simulator's completed response.
- ahpd-pi-live is manual dispatch only. The first step probes the
  documented anonymous Kilo endpoint with a fixed free model
  nvidia/nemotron-3.5-super-vl:free (an explicitly free model may be chosen
  with AHP_KILO_MODEL). Require exact function arguments and streamed
  tool-result response. The second step exercises the same native
  collaboration with real inference, even if an ordinary probe assertion
  fails. No provider token, paid fallback or test-level retry.
- Only a confirmed HTTP 429 on the initial anonymous probe is an allowed
  skip. It reports NOT VERIFIED and skips the subsequent native step
  before any native turn is submitted. Later 429, malformed arguments,
  transport errors and native/durable delivery errors fail the test.
  A skip never counts as a live pass. Deterministic acceptance is unchanged.
- Local invocation: bash tests/ahpinterop/ahpd.sh contract. For live
  experiments, run bash tests/ahpinterop/ahpd.sh provider first; proceed
  with bash tests/ahpinterop/ahpd.sh live only on an actual probe PASS.
  The script uses disposable private configuration, builds existing
  binaries and cleans up on exit.

The ahpd embedded SDK does not load the Pi CLI's built-in MCP extension.
The existing user-level pi-mcp-adapter extension provides the native
mcp tool; no custom bridge or shell workaround is used. The test exposes
only put_state and send_message, disables built-in filesystem/shell tools
and extension-driven installation/script saving, and configures a
reviewer-only bearer with an ephemeral verified TLS CA. The host is
trusted-local; this does not demonstrate per-chat credential isolation,
provider-resource authentication or real inference for the A2A simulator.

Sources:
- ahpd: https://github.com/ahpio/ahpd/blob/97eb3755e2695fd7e10153dd2dcd91c1664eae5b/packages/agent-pi/src/session.ts
- MCP extension: https://github.com/nicobailon/pi-mcp-adapter/tree/0beff98460567cd228ae08d99db5f169a1ad3034
- Provider: https://kilo.ai/docs/gateway/authentication

### CI evidence

- Initial inference probe 133a718: failed exact empty-object arguments;
  corrected to an explicit required key (not a relaxed validation).
  4464c7e subsequently passed the provider and native inference gates.
- Configuration-only MCP experiment cda3c21: deterministic model did
  not receive the configured MCP tool; native collaboration was not
  verified. Using the existing extension resolved this without changing
  production code.
- 0122d23, run 46274790950: deterministic job 141383491788 passed (4.75s).
  Live jobs 141383491526 and 141384485397 passed (11.96s and 11.05s
  native collaboration). Third job 141385752757 failed the initial probe
  with HTTP 429; the subsequent native error cause was unconfirmed.
  No retry/fallback/skip was used on that run.
- c314987, run 46276091461: deterministic job 141387555039 passed (5.13s);
  live job 141387555136 passed provider round trip (2.79s) and native
  collaboration (18.28s), not a skip. Existing interop/daemon/fault tests
  passed (10.34s/55.83s/35.44s), and all eight general Checks jobs in
  46276091482 passed. Three successful full live collaboration runs,
  with one intervening rate-limited failure; not three consecutive
  passes. The new initial-429 skip branch was not exercised on this run.

The mandatory deterministic test is the repeatable acceptance gate;
manual real inference provides supplemental evidence, not an external
provider availability guarantee.
