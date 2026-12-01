# Actor-owned engineering contract team (manual example)

Resolve a GitHub issue with four autonomous OpenCode agents sharing a living Markdown contract. The example is experimental, **manually smoke-tested once, not CI-tested**, and not a proven-in-use marketplace contract. The [reported end-to-end smoke test](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7319184590) exercised the v1.0.2 launcher at commit `f903c4b` against playground issue #272. The launcher now spells out the four native gateway and registration commands and uses workspace-local OpenCode configuration (#84); this revised launcher and tool exposure need a new end-to-end smoke test. The contract and professional roles are unchanged; common tool-access guidance covers direct MCP or codemode. No changes to the daemon or core, no workflow scheduler. The launcher starts tools only; agents decide how to fulfil the contract and provision their own worktree. See [ESSENTIALS.md](ESSENTIALS.md) for transferable methodology and [EXPERIMENTS.md](EXPERIMENTS.md) for the reported evidence and failures behind this example.

## Prerequisites

Use a trusted, disposable Linux host and workspace. Inherit mode exposes your native OpenCode environment, saved provider logins, configuration and permissions to the agents. Loopback HTTP is unauthenticated; a worktree and role prompts are **not a sandbox**. Approve access to the target code/model provider; never run untrusted issue code or expose these ports remotely. All agents need their native permissions for the work they actually do. Rules attached only to another named OpenCode agent are not inherited by standalone roles.

Runtime pins for the next validation run (historical experiments 2–4 used gateway v0.10.3; see [EXPERIMENTS.md](EXPERIMENTS.md)):

| Tool | Version/source |
| --- | --- |
| Agentiplex / agentiplexd | [v0.2.1](https://github.com/tbrandenburg/agentiplex/releases/tag/v0.2.1), installed globally |
| opencode-a2a-lite | [v0.10.4](https://github.com/tbrandenburg/opencode-a2a-lite/tree/v0.10.4) |
| OpenCode | 2.4.2 |
| Model | github-copilot/claude-sonnet-5.5 |
| Bun | 1.4.4 (recommended by gateway upstream) |
| Node | 22+ |
| Other | Bash, Git, GitHub CLI, curl, iproute2 (ss), util-linux (setsid) |

If needed, install the two npm packages with `npm install --global @opencode/cli@2.4.2 @tbrandenburg/opencode-a2a-lite@0.10.4`. Install Agentiplex from its release binaries or the repository's normal build/install instructions. Verify `gh auth status`, `opencode --version`, `opencode-a2a-lite --version`, and `opencode models github-copilot`. Confirm the configured model works with an ordinary `opencode run --model github-copilot/claude-sonnet-5.5 "Respond with OK."` (real inference). Use enough free disk for embedded JetStream (at least ~560 MB plus logs, clones and build output).

## Quick start

From a disposable parent directory (not a checkout you want to keep clean), use the absolute path to this example's launcher:

```bash
ACCEPT_INHERITED_ACCESS=yes bash /path/to/agentiplex/examples/contract-engineering/up.sh \
  "Resolve issue #123 in the GitHub repository owner/project."
```

Run with `bash up.sh` in a terminal, not by sourcing it into an interactive job-control shell. A first smoke-test attempt wrapped in `timeout 600 bash up.sh … | tail` was followed by gateway shutdown; the later [lifecycle investigation](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7321668282) could not reproduce it. The cause remains unknown; direct invocation is the recommended simple path.

Replace the example with an issue you are authorized to work on. The script creates `./engineering/` beneath your current directory, including empty repository/worktree directories and a new private run directory under `state/`. It copies the example's `opencode.json` into the root only if neither `opencode.json` nor `opencode.jsonc` exists, substitutes the objective and absolute root literally in a copy of the template, rejects invalid/empty input, starts the daemon on port 8080, starts and registers the four gateways **one at a time after their Agent Cards are available** on 8001–8004, and publishes the instantiated Markdown via create-only revision 0. It prints the actual native CLI commands and run directory. Review the instantiated contract before submitting. If startup fails, the script attempts to stop its verified started process groups and preserves diagnostics. No objective is submitted by the launcher.

In separate terminals, run the printed state-watch and event capture commands **before** sending. Then submit the printed native CLI command once (for example):

```bash
agentiplex --server http://127.0.0.1:8080 send orchestrator \
  "Resolve issue #123 in the GitHub repository owner/project." \
  --idempotency-key engineering-objective --wait
```

Use ordinary send, not `--until-done`. Its wait covers only the initial delivery. The subsequent actors directly hand over responsibility according to the living contract. No polling script tells actors what to do. Do not send unrelated work to this dedicated daemon.

Example layout (generated paths depend on the objective):

```text
./engineering/
  repositories/     # team-managed clones
  worktrees/        # team-managed issue worktrees
  state/run.XXXXXX/
    contract.md     # initial instance, not the living state
    template.md
    *.md            # composed native role prompts
    *.log
    jetstream/
    pids            # live process identities; renamed stopped-pids on shutdown
```

The living instance is `engineering/contract` in Agentiplex shared state. The local Markdown template remains unchanged. The gateway startup directory is fixed; agents explicitly use the contract's absolute worktree for their operations.

## Native commands (without the launcher)

The convenience launcher is optional. From the chosen parent directory, create `./engineering/{repositories,worktrees,state}`, resolve the absolute root with `cd ./engineering && pwd -P`, and choose a fresh private run directory. Copy `contract.md` there and replace exactly the two placeholders with the sentence objective and absolute root. Review nonempty content and the 16 KiB state-value limit. Compose each role by concatenating `roles/common.md` and the matching role Markdown into a private file.

Start the daemon in its own terminal:

```bash
agentiplexd --mcp --storage /absolute/run/jetstream
```

Wait until `curl -fs http://127.0.0.1:8080/readyz` succeeds. Put the following native configuration in `/absolute/engineering/opencode.json` (or use [the supplied file](opencode.json)). Do not overwrite an existing JSON/JSONC configuration; merge the required settings yourself.

```json
{
  "model": "github-copilot/claude-sonnet-5.5",
  "mcp": {
    "agentiplex": {
      "type": "remote",
      "url": "http://127.0.0.1:8080/mcp",
      "timeout": 2700000
    }
  }
}
```

No inline export is needed. The [SA3 investigation](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7321669188) verified this configuration with direct OpenCode and a single inherited-role gateway. Existing `OPENCODE_CONFIG_CONTENT` is preserved by the launcher and has higher precedence; inspect its effective model/MCP settings locally and resolve any conflict before submitting. The gateway still injects the standalone role internally. In OpenCode 2.4.2 the flat MCP form can expose Agentiplex via codemode `execute` (`tools.agentiplex.get_state`, etc.) rather than direct tool names. Verify the configured model and available tools, including real `get_state`/`put_state`/`send_message` use in the contract run; do not infer availability from registration. The earlier V2 schema failure was not reproduced.

Start these four commands in separate terminals, **one at a time**. Wait for each agent card at `http://127.0.0.1:PORT/.well-known/agent-card.json` before starting the next. Gateway v0.10.4 addresses omitted inherited roles and permanent ACP bridge failure ([#119](https://github.com/tbrandenburg/opencode-a2a-lite/issues/119), [#120](https://github.com/tbrandenburg/opencode-a2a-lite/issues/120)); sequential startup is retained for this example until the revised runtime has been smoke-tested:

```bash
opencode-a2a-lite --name orchestrator --port 8001 --access inherit \
  --workspace /absolute/engineering --system-prompt-file /absolute/run/orchestrator.md

opencode-a2a-lite --name developer --port 8002 --access inherit \
  --workspace /absolute/engineering --system-prompt-file /absolute/run/developer.md

opencode-a2a-lite --name tester --port 8003 --access inherit \
  --workspace /absolute/engineering --system-prompt-file /absolute/run/tester.md

opencode-a2a-lite --name reviewer --port 8004 --access inherit \
  --workspace /absolute/engineering --system-prompt-file /absolute/run/reviewer.md
```

Native configuration and saved login are inherited; no global configuration file is modified. See [inherited standalone roles](https://github.com/tbrandenburg/opencode-a2a-lite/blob/v0.10.4/docs/native-roles.md#inherited-standalone-roles-issue-117). Register the four gateways from another terminal:

```bash
agentiplex --server http://127.0.0.1:8080 register orchestrator http://127.0.0.1:8001
agentiplex --server http://127.0.0.1:8080 register developer http://127.0.0.1:8002
agentiplex --server http://127.0.0.1:8080 register tester http://127.0.0.1:8003
agentiplex --server http://127.0.0.1:8080 register reviewer http://127.0.0.1:8004
```

The daemon `/readyz` confirms broker readiness, and an Agent Card/registration confirms card reachability (with a standalone role, initial role selection has completed). Neither guarantees provider/model execution or MCP tool availability. First work can initialize those lazily and take longer. If the bridge subsequently fails, the gateway can remain reachable on older versions (see [gateway #120](https://github.com/tbrandenburg/opencode-a2a-lite/issues/120)). Inspect actual delivery results; do not replay uncertain work.

Publish the approved instance:

```bash
agentiplex --server http://127.0.0.1:8080 state put engineering contract \
  --file /absolute/run/contract.md --revision 0
```

Observe and submit with the commands above.

## Inspect, recover, stop

```bash
agentiplex state watch engineering
agentiplex events --follow --after 0
agentiplex state get engineering contract
agentiplex messages list
agentiplex notes list engineering
```

These inspection commands assume the default loopback server; add `--server http://127.0.0.1:8080` if needed. State watch emits values and revisions, including a snapshot; events provide timings/delivery IDs but not historical state values. Capture both as JSONL in separate terminals. Wait for the state-watch snapshot and ready marker before submitting. Experiments 2 and 3 captured revisions with `events --follow --after 0` plus immediate `state get`, which can miss intermediate writes. The v1.0.2 smoke test captured all six revisions with state watch; completeness across longer runs, reconnects or different workloads is not established. A reconnect gives a fresh snapshot, not durable historical replay; mark gaps as unobserved. Notes are optional. Dashboard: http://127.0.0.1:8080/ui/.

Completion requires the final contract closed with evidence for all obligations and all relevant deliveries settled; independently verify candidate and contract rather than trust the status. A blocked or stalled run is a result, not a reason to synthesize evidence. A contract write and message admission are separate durable operations; if interrupted, inspect the current owner, revision and receipts. Only reattach/retry the identical intended submission using the same stable idempotency key and payload when safe. Do not replay uncertain work with a new key. Delivery IDs can repeat across independent daemons when idempotency keys and targets repeat; correlate revisions and receipts only within a single run's storage/events. Fresh storage is required for every independent run: reusing storage risks reattachment to old work (or a conflict for a changed payload). See [actor-owned recovery limitations](../discussion-team/README.md#actor-owned-contract-direct-handovers).

After all work settles, save the final state, delivery details and independent verification. Stop once with the launcher-printed `bash /path/to/agentiplex/examples/down.sh /absolute/run` while the recorded process groups are still the live team. The helper checks the recorded leader's PID, start time, session and process group, sends TERM only to matching groups, and reports remaining groups after a bounded wait. On success it archives the active PID file as `stopped-pids`. Use only the current live run; do not use old or copied PID records (the earlier PID-only format is rejected). If using separate foreground terminals, stop them with Ctrl-C or your normal service manager. Keep the run directory and worktree for reproducibility. Archive records before any eventual cleanup and never delete active state. For another objective, use the same parent and a fresh run directory (the launcher creates one automatically); reuse suitable clones, not old contract state. Run one team at a time on these ports.

## Reproducibility

Freeze the exact template, common prompt, role prompts, runtime versions and model for a set of independent runs. Archive the approved instance, all observed revisions, events, delivery results, base/candidate commits and verification. Include failures, intervention and observer gaps. Distinguish engineering success from contract compliance; do not label a contract proven-in-use from one model and a few small issues. See [EXPERIMENTS.md](EXPERIMENTS.md) for what has and has not been demonstrated.
