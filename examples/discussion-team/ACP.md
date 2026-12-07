# Native ACP actor-owned discussion

This is the same [living Markdown contract](contract-actors.md) and [role instructions](roles/) as the existing example, with one managed `opencode acp` process and no A2A gateways. Use a disposable trusted-local workspace, Linux, embedded synchronous storage and the pinned OpenCode version from [examples/README](../README.md).

As an alternative to a static `runtimes:` block, with `registry.allow_command_registration: true` each actor can be registered at runtime as its own dedicated process: `agentiplex register lead acp --cwd /work/lead -- opencode acp`. The child receives only the minimal environment (no request-supplied or inherited variables), so settings such as `NODE_EXTRA_CA_CERTS` for an HTTPS MCP daemon require the static runtime with `pass_env` instead. The opt-in grants the operator credential process-execution authority as the daemon OS user (not a sandbox); see [command-backed registration](../../docs/ACP.md#command-backed-registration-dedicated-process).

Configure the existing authenticated HTTPS daemon with MCP enabled and a distinct `token_file` for each registry agent. Use one canonical working directory per actor and use the existing role Markdown as the native primary agent's `system` value. In each directory, native `opencode.json` uses its own token file and selected primary agent:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "model": {"providerID": "opencode", "model": "big-pickle"},
  "mcp": {
    "servers": {
      "agentiplex": {
        "type": "remote",
        "url": "https://localhost:19080/mcp",
        "oauth": false,
        "codemode": false,
        "protocol": "auto",
        "headers": {"Authorization": "Bearer {file:/private/lead.token}"}
      }
    }
  },
  "default_agent": "lead",
  "agents": {
    "lead": {
      "mode": "primary",
      "system": "Insert the existing lead role Markdown here",
      "permissions": [
        {"action": "*", "resource": "*", "effect": "deny"},
        {"action": "agentiplex_get_state", "resource": "*", "effect": "allow"},
        {"action": "agentiplex_put_state", "resource": "*", "effect": "allow"},
        {"action": "agentiplex_send_message", "resource": "*", "effect": "allow"}
      ]
    }
  },
  "warming": false
}
```

Use the respective expert/critic token, agent ID and role in their directories. Trust your daemon CA explicitly (for the runtime, `NODE_EXTRA_CA_CERTS` via `pass_env`; for CLI, `--ca-file`). Never disable certificate validation, pass the operator credential to the runtime, use the same token for multiple actors, or put secrets in prompts. Keep credentials outside the workspace. Native permissions are cooperative tool restrictions, not a sandbox or protection against malicious same-OS-user agents. Shared contract ownership remains a working agreement, not server-enforced write authorization.

After the daemon is ready, run the existing [actor-owned contract commands](../../README.md#actor-owned-contract-direct-handovers) as operator using the configured HTTPS server and operator token. The first wait observes only the lead's first turn; the contract's final state proves overall completion.

The opt-in test reuses the existing contract observer and verifies every handover's authenticated `caller`, scoped idempotency key and ACP protocol, not merely a claimed actor name:

```sh
make dashboard-assets
AGENTIPLEX_LIVE_ACP_ACTORS=1 go test -count=1 -v -timeout 18m ./tests/examples -run '^TestLiveACPActors$'
```

This live test is separate from the provider-free suite. Do not treat this example as verified until the live contract test actually passes.

## Provider-independent identity gate

Run `AGENTIPLEX_LIVE_ACP_ACTORS=1 go test -count=1 -v -timeout 8m ./tests/examples -run '^TestScriptedACPActors$'` after building dashboard assets. It uses the same real OpenCode process, authenticated daemon and directory configurations, but a loopback scripted model returns ordinary tool calls. The model fixture has no MCP credentials and never calls Agentiplex. The operator verifies the actual native system role, three caller-scoped handovers (same key, distinct callers), and four completed ACP turns. It proves runtime integration, not autonomous reasoning. The model-backed living contract test remains a separate, unchanged acceptance gate; the observed initial-turn free-model quota failure is reported as skipped, not as passing autonomous acceptance.

CI reports the provider-independent identity job separately from the real-model job. Both must pass (not skip) for full autonomous acceptance; rerunning failed jobs need not rerun the identity gate. For an explicitly approved alternate model that needs no additional credentials, the live actor test accepts the existing example test option `-args -model provider/model`. The default remains `opencode/big-pickle`. No automatic paid-model fallback, quota bypass or retry of uncertain work is performed.

CI allows a narrowly scoped skip only when the initial operator-submitted Lead receipt is durably `uncertain` with ACP error -32603 and structured `provider.free-limit`, no model output or additional deliveries exist, and the objective and initial contract are unchanged. The CLI must have observed that exact terminal receipt. The deterministic identity test, A2A scenarios, subsequent contract errors, unknown failures, rate limits and permission failures remain strict. A skip does not validate autonomous collaboration or change the durable outcome. No uncertain work is replayed.
