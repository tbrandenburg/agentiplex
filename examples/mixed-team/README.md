# Native mixed-team quickstart

One daemon, one embedded JetStream, three native actors. No A2A gateway,
workflow engine or external inference account is needed for the deterministic
run.

| Actor | Native execution | Collaboration |
| --- | --- | --- |
| Architect | Independent A2A service | Authenticated MCP |
| Developer | Managed OpenCode ACP session | Authenticated MCP |
| Reviewer | Existing ahpd/Pi AHP chat | Authenticated MCP |

The operator sends one initial message. The architect writes a requirement
and hands over to the developer. The developer reads it, writes a proposal
and hands over to the reviewer. The reviewer writes a verdict and returns
work to the architect. All three handovers use the same caller-scoped key.

## Run the verified example

Use Linux with Git, Go 1.26+, GNU Make, Bash, Node 22.19+ and Bun 1.4.4.
Use a trusted disposable environment and synthetic inputs only. From the
checkout root:

```sh
npm install --global @opencode/cli@2.4.1
opencode --version
bash tests/ahpinterop/ahpd.sh mixed
```

The existing acceptance script builds the daemon, CLI and independent A2A
actor, installs the pinned ahpd/Pi packages and native Pi MCP extension
into a private temporary directory, starts native runtimes and one daemon,
and runs the contract. It cleans up when finished. It uses real protocol
boundaries with scripted model responses, HTTPS MCP, distinct actor
credentials and independent verification of durable receipts and state
across a daemon restart. Look for `--- PASS: TestMixedProtocolCollaboration`.

For optional real inference, with the same prerequisites:

```sh
bash tests/ahpinterop/ahpd.sh mixed-live
```

Architect and reviewer use the anonymous Kilo free model. OpenCode's free
model is probed first for the developer; only a confirmed quota rejection
permits a fresh isolated ACP probe using Kilo. The selected provider remains
fixed after activation. Initial confirmed quota limits can explicitly skip
the live test (NOT VERIFIED); any failure after activation fails the run.
Look for `--- PASS: TestMixedProtocolLive`, not merely a green job.

This is an automated, disposable quickstart, not an interactive team launcher.
It does not leave processes or receipts available for later CLI inspection.

## Connect your own actors

The following is a binding fragment, not a complete ready-to-run config.
Start your own A2A service and provision an existing chat using your native
AHP host; create the developer workspace and configure OpenCode in it.
Use real paths, exact native chat URI and your own credentials.

```yaml
runtimes:
  local:
    protocol: acp
    command: [opencode, acp]
registry:
  agents:
    architect: {url: "http://127.0.0.1:8001", token_file: /secure/architect}
    developer: {runtime: local, cwd: /workspace/developer, token_file: /secure/developer, description: Implements changes, skills: [{id: implement, tags: [go, review]}]}
    reviewer:
      ahp_host: ws://127.0.0.1:8787/ahp
      ahp_chat: ahp-chat:/existing-reviewer-chat
      token_file: /secure/reviewer
      description: Reviews changes
      skills: [{id: review, tags: [security, review]}]
```

Add the [secure server and operator configuration](../../docs/DEPLOYMENT.md#static-credentials-and-tls),
configure the runtimes' native MCP clients with distinct matching agent
credentials and trusted TLS, and supply their role instructions. For
OpenCode with a private CA, allowlist `NODE_EXTRA_CA_CERTS` in `pass_env`.
See [ACP](../../docs/ACP.md), [AHP](../../docs/NATIVE-AHP.md) and
[MCP](../../docs/MCP.md). Start the daemon with your completed config,
then use the existing CLI with your configured server, operator token and CA
(replace these example values):

```sh
ap() { agentiplex --server https://127.0.0.1:8080 --token-file /secure/operator --ca-file /secure/ca.crt "$@"; }
ap agents list
ap discover --tag review   # ACP and AHP declared skills; A2A from its card
ap send architect "Review requirement 42" --wait
ap messages list
ap state get mixed verdict
```

These commands illustrate normal operator use; your agents must implement
the collaboration behavior and state convention. The verified synthetic
scenario and precise native setup are in the
[existing acceptance implementation](../../tests/mixedactor/README.md).
No automatic session creation for AHP, provider switching after activation,
or cross-actor orchestration is implied.

## Verified scope

[Deterministic final gate](https://github.com/tbrandenburg/agentiplex/actions/runs/46490039162/job/142099859244):
8.59 seconds. [Real-model mixed run](https://github.com/tbrandenburg/agentiplex/actions/runs/46484543139/job/142080466562):
37.05 seconds, no skips, Kilo selected for the ACP developer. Verified one
operator activation, three authenticated handovers, four completed native
deliveries, independent shared state and stable native references across
daemon restart without redispatch.

This is one successful real-model run with fixed role prompts, not a
general reasoning or reliability claim. Free-provider quotas vary.
The OpenCode-first full live path and combined quota-skip path remain
unverified end-to-end. One reviewer credential in a trusted host does not
prove per-chat isolation; separate directories are not OS sandboxes.
Use synthetic or public data only. See [test evidence and limits](../../tests/mixedactor/README.md).
