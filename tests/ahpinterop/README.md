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
