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
the independently published ahpd server and its embedded native Pi backend.
The first candidate is pinned to server, SDK and Pi plugin 0.16.0-rc.2
(upstream source inspected at 97eb3755e2695fd7e10153dd2dcd91c1664eae5b).
This prerelease has explicit keyless OpenAI-compatible endpoint support.
The npm install must resolve the exact requested versions; no version fallback.

- ahpd-pi-contract runs a real native host, native Pi, the official Go SDK
  and actual Agentiplex daemon/CLI against a local deterministic SSE model
  fixture. Require AHP 1.0.0 negotiation, authoritative acceptance, native
  observation after disconnect, then one real durable CLI delivery into the
  existing chat. Verify exact native turn IDs, two native turns, and exactly
  two actual model requests without authorization headers.
- ahpd-pi-live runs on manual dispatch and temporarily on the PR5a
  foundation branch's pull requests. The same test runs against Kilo
  Gateway's documented anonymous endpoint. Two separately reported steps probe a real function
  call with exact required arguments and streamed tool-result response, then
  exercise the real native host even if the probe fails. Both must pass. The fixed default
  model is nvidia/nemotron-3.5-super-vl:free; an explicitly free model can be
  selected with AHP_KILO_MODEL for local experiments. No paid fallback, provider token or retry. The only allowed skip is an
  actual HTTP 429 on the initial anonymous probe before native execution;
  the native step is then explicitly skipped, not verified. All later
  failures (including later HTTP 429 or native error) fail the experiment.
- Local invocation: bash tests/ahpinterop/ahpd.sh contract or live. The
  provider probe is run separately with bash tests/ahpinterop/ahpd.sh provider.
  The host script uses a disposable configuration, installs only pinned top-level
  npm packages, builds the existing binaries and cleans up on exit. No Go
  module or production code changes. The model fixture is not a host or
  protocol replacement.

Important boundary: the upstream Pi session implementation does not start
external MCP servers; it leaves them to Pi extensions. The host's own MCP
endpoint and its configured server list are not evidence of outbound MCP
calls by Pi. Therefore this first increment deliberately tests inference
and unchanged native execution, not authenticated MCP handovers. Do not
claim PR5a complete until an existing compatible native Pi MCP extension
or another independent native AHP harness is verified with authenticated
Agentiplex calls. No custom identity bridge or shell-based substitute.
Upstream source: https://github.com/ahpio/ahpd/blob/97eb3755e2695fd7e10153dd2dcd91c1664eae5b/packages/agent-pi/src/session.ts
Provider docs: https://kilo.ai/docs/gateway/authentication

First live run 46267567741 / job 141360890861 (133a718): anonymous Kilo
returned the expected tool identity but failed the empty-object argument
assertion; the exact returned argument shape was not logged. The real host
step did not run. The deterministic ahpd/Pi gate passed (2.97s), and all
three existing AHP tests passed. Use an explicit required key argument
instead of an empty schema in the next experiment, retaining strict checks
and bounded shape diagnostics. Run both live steps independently, without
ignoring failure, retries or quota skips.

Next gate: the built-in Pi user-level MCP configuration (see
https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/mcp.md)
is distinct from ahpd's backend startMcpServer implementation. Try it without
an extension or bridge. The private configuration uses an ephemeral TLS CA
and reviewer bearer, with only put_state and send_message exposed directly.
The actual model must call both; the test observer verifies state and exactly
one caller-scoped handover to the existing deterministic SDK A2A simulator.
The scripted fixture only emits model tool requests, never calls MCP.
Four scripted model requests are expected (direct turn, two tool calls,
final answer). The live mode uses the same scenario and fixed Kilo model.
This is experimental until both CI gates pass. No multi-chat credential
isolation claim, no production changes and no real-model claim for the
simulated A2A recipient. Resolved Pi versions are logged by npm ls.

The configuration-only run 46274421542 established Pi 1.7.0 resolves and
native AHP direct execution still passes, but the scripted provider did
not see the native mcp__agentiplex__put_state tool. The separate real Kilo
provider probe passed (1.92s); live native collaboration failed its
assertion. The embedded SDK constructs a resource loader without the CLI's
built-in extension factories, so plain mcp.json cannot prove discovery.

Try the existing pi-mcp-adapter 7.0.1 (upstream tag v7.0.1, commit
0beff98460567cd228ae08d99db5f169a1ad3034) as a user-level extension, pinning
the now-observed Pi 1.7.0 versions too. Its registered native mcp tool
lazily discovers and invokes the configured remote server; the scripted
provider selects that tool, never makes the MCP request itself. Expose
only the two test operations, disable built-in filesystem/shell tools
and extension-driven installation/script saving, use explicit CA
verification. The AHP host and all production Agentiplex code remain
unchanged. No claim of success until CI proves it.

Rate-limit policy: on unchanged head 0122d23, two full live authenticated
collaboration passes (jobs 141383491526 and 141384485397) were followed by
job 141385752757 failing its initial probe with HTTP 429 (0.12s); the
subsequent native turn ended in an error of unconfirmed cause (17.04s).
The deterministic contract and existing AHP regressions passed. Only the
initial HTTP 429 now produces an explicit Go test skip and CI step output;
no native turn is attempted in that case. No skipping a malformed tool call,
transport failure, later rate limit, or any native/durable delivery error.
A skip does not count as a live pass or evidence of provider availability.
