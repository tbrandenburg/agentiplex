# Public A2A interoperability

Register and query the independent, publicly hosted [Heym Site Agent](https://heym.run/.well-known/agent-card.json) using native Agentiplex CLI commands and A2A 1.0 JSON-RPC over HTTPS. No OpenCode, Docker, model account, API key or MCP server is needed.

From the repository root, with Go 1.26+, Node 22, Make, Bash, curl, jq and outbound HTTPS access:

```sh
make build && sudo make install
out=$(mktemp -d)
bash examples/public-a2a/run.sh "$out"
cat "$out/response.json"
```

The example uses a disposable loopback daemon (port 19080; keep it free), an embedded broker and an explicit allowlist for `https://heym.run`. It registers `heym`, discovers its skills, submits `What is Heym?` once, and waits for that delivery's response. The public endpoint is a site information agent, not a second local runtime.

The [Actions workflow](../../.github/workflows/public-a2a.yaml) retains the public Agent Card, registration, discovery, admission receipt, completed delivery and native response, delivery status/list, event log and daemon/CLI logs when available (seven days, including failure). No credentials, workspace contents or broker storage are exported. Responses are untrusted public content; inspect them as data. The example verifies a completed delivery and a nonempty A2A message, not the factual accuracy of its answer.

The observer detaches after 90 seconds; there is no remote execution deadline or automatic resubmission. The isolated daemon and temporary broker storage are removed on exit. Only public, non-sensitive inputs are suitable for this example. External service or network failure means interoperability was not verified. The workflow is manual or triggered by changes to this example itself, not a required general merge gate.
