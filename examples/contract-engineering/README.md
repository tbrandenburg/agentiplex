# Actor-owned engineering contract team

Four autonomous agents resolve a GitHub issue using a shared living Markdown [contract](contract.md). The launcher starts tools and captures evidence; it never schedules agents or submits work. The agents decide how to fulfil the contract.

**Experimental, manual inference example.** The launcher with gateway v0.10.5 and contract 1.0.3 has been run with real agents 25 times (15 on v1.0.2, 10 on v1.0.3, all on small Python issues in one repository, one model); see [EXPERIMENTS.md](EXPERIMENTS.md) for results and limits, including two v1.0.2 stalls. The setup below now pins v0.10.6 for improved diagnostics; that version has not yet been verified in this campaign. See [ESSENTIALS.md](ESSENTIALS.md) for the collaboration method and [EXPERIMENTS.md](EXPERIMENTS.md) for historical results.

## Quick start

Use a **trusted, disposable Linux environment**. The agents inherit your native OpenCode config, credentials, tools and permissions. Role prompts and worktrees are not a sandbox. The local HTTP ports are unauthenticated. Only work on authorized repositories/issues; do not expose the ports or run untrusted issue code.

### 1. Install once

Use the current Agentiplex checkout's binaries (for repeatability, build the exact commit being tested), plus OpenCode 2.4.2, gateway 0.10.6, Bun 1.4.4, Node 22+, Git, GitHub CLI, Bash, curl, iproute2 and util-linux:

```bash
cd /absolute/path/to/agentiplex
make build
export PATH="$PWD/bin:$PATH"
EX="$PWD/examples/contract-engineering"
npm install --global @opencode/cli@2.4.2 @tbrandenburg/opencode-a2a-lite@0.10.6
gh auth status
opencode models github-copilot
```

Sign in to GitHub CLI and OpenCode if needed. The supplied [opencode.json](opencode.json) selects `github-copilot/claude-sonnet-5.5` and the loopback Agentiplex MCP server. To check the provider before the team run, optionally run `opencode run --model github-copilot/claude-sonnet-5.5 "Respond with OK."` (real inference). Use enough disk for embedded JetStream (~560 MB plus logs, clones and build output).

### 2. Start a team

For the first repeatability run, use the known [playground #272](https://github.com/tbrandenburg/playground/issues/272) task, or replace it with an authorized issue:

```bash
mkdir -p ~/agentiplex-trials
cd ~/agentiplex-trials
mkdir trial-001
cd trial-001
ACCEPT_INHERITED_ACCESS=yes bash "$EX/up.sh" \
  "Resolve issue #272 in the GitHub repository tbrandenburg/playground."
```

Run with Bash, not by sourcing the script. It prepares the instance, starts a dedicated local daemon, four gateways, and native state/event observers. It waits for the initial observation boundary and prints the run directory and exact native commands to use next. If startup fails, inspect the retained logs; no objective has been submitted.

### 3. Review, submit and inspect

Run the printed sections separately, in order. First change into the printed run directory (`cd ...`) and review `cat contract.md`. If approved, execute the printed ordinary send of the exact saved objective:

```bash
agentiplex --server http://127.0.0.1:8080 send orchestrator \
  --file objective.txt --idempotency-key engineering-objective --wait
```

No separate observer terminals are needed. Open the dashboard at http://127.0.0.1:8080/ui/ or run the printed state-get and messages-list commands. **The wait covers the first delivery, not contract completion.** Subsequent actors hand over responsibility directly. Do not send unrelated work to the dedicated daemon.

### 4. Finish and repeat

When the contract is closed and all relevant deliveries have settled, independently verify the candidate and evidence. Save the final state and delivery list with the printed commands, complete the run's `REPORT.md` and stop with the printed `bash .../examples/down.sh .` command from that run directory. Blocked/stalled/failed runs are results too: retain their evidence, reconcile any active or uncertain work before stopping or retrying, and never fabricate closure.

For an independent trial, create a **new empty parent directory** (e.g. `trial-002`) and run the same command with the same template, prompts, versions and model. This isolates clones/worktrees as well as storage. Run one team at a time on ports 8080 and 8001–8004. Reusing the same parent creates fresh run storage, but may reuse clones/worktrees/config; record that as a different test condition.

## What is saved

```text
engineering/
  opencode.json             # copied only if no workspace JSON/JSONC exists
  repositories/             # team-managed clones
  worktrees/                # team-managed issue worktrees
  state/run.XXXXXX/
    objective.txt           # exact submitted text, no added newline
    contract.md             # approved initial instance
    template.md
    orchestrator.md ...     # composed role prompts
    versions.txt            # tool versions, input/config hashes
    initial-state.json
    state-watch.jsonl
    events.jsonl
    *.log
    jetstream/
    pids                    # renamed stopped-pids after shutdown
    REPORT.md               # operator fills in independent findings
    final-state.json        # saved by operator before stopping
    deliveries.json        # saved by operator before stopping
```

The living instance is `engineering/contract` in Agentiplex state, not the initial file. Logs, evidence, candidate and local config may contain sensitive material: keep the run private and do not publish secrets or unapproved code. The launcher records input hashes and whether nonempty inline configuration exists, not its contents, credentials or all resolved global settings. Confirm the actual model and tools separately.

## Native commands (without the launcher)

The launcher follows the same sequence of explicit native commands shown here, plus simple Bash for preparation, bounded readiness checks, process bookkeeping and passive evidence capture. It does not interpret the contract or wrap native commands in a launcher framework. Prepare the absolute engineering root and fresh private run directory, create repository/worktree subdirectories, copy the supplied `opencode.json` only if no workspace config exists, instantiate the two placeholders in `contract.md`, and concatenate `roles/common.md` with each professional role. Review the nonempty contract (maximum 16 KiB UTF-8).

Start the daemon in its own terminal:

```bash
agentiplexd --listen 127.0.0.1:8080 --broker-mode embedded --mcp \
  --storage /absolute/run/jetstream
```

Wait for `curl -fs http://127.0.0.1:8080/readyz`. Start the four gateways in separate terminals. Wait for each Agent Card (`http://127.0.0.1:PORT/.well-known/agent-card.json`) before starting the next:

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

Register and publish:

```bash
agentiplex --server http://127.0.0.1:8080 register orchestrator http://127.0.0.1:8001
agentiplex --server http://127.0.0.1:8080 register developer http://127.0.0.1:8002
agentiplex --server http://127.0.0.1:8080 register tester http://127.0.0.1:8003
agentiplex --server http://127.0.0.1:8080 register reviewer http://127.0.0.1:8004
agentiplex --server http://127.0.0.1:8080 state put engineering contract \
  --file /absolute/run/contract.md --revision 0
```

For manual observation, use two terminals before submission:

```bash
agentiplex --server http://127.0.0.1:8080 state watch engineering | tee /absolute/run/state-watch.jsonl
agentiplex --server http://127.0.0.1:8080 events --follow --after 0 | tee /absolute/run/events.jsonl
```

Wait for the state-watch ready marker. Save the exact objective (without a trailing newline) in the run directory and submit from there, for example:

```bash
cd /absolute/run
printf '%s' 'Resolve issue #272 in the GitHub repository tbrandenburg/playground.' > objective.txt
agentiplex --server http://127.0.0.1:8080 send orchestrator \
  --file objective.txt --idempotency-key engineering-objective --wait
```

The objective must exactly match the approved contract. Stop foreground processes yourself once work settles. No `--until-done`, blocking ask or external workflow engine is needed.

## Inspect, recover, stop

- **Configuration:** native workspace configuration and saved login are inherited. Existing JSON/JSONC is never overwritten. An existing `OPENCODE_CONFIG_CONTENT` has higher precedence; inspect its effective settings locally before submission. OpenCode 2.4.2 can expose the remote MCP via codemode `execute` instead of direct tool names. See [SA3](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7321669188) and [inherited standalone roles](https://github.com/tbrandenburg/opencode-a2a-lite/blob/v0.10.6/docs/native-roles.md#inherited-standalone-roles-issue-117). No global config is modified. Rules attached only to another named native agent are not inherited.
- **Readiness:** broker readiness and card reachability (with role validation) do not guarantee inference/MCP. First work can initialize provider/MCP lazily. Gateway 0.10.5 addressed [#119](https://github.com/tbrandenburg/opencode-a2a-lite/issues/119) and [#120](https://github.com/tbrandenburg/opencode-a2a-lite/issues/120); sequential startup is retained until validated on the revised runtime.
- **Observation gaps:** a native state watch expires after five minutes or on disconnect; the launcher starts one stream, not a reconnect supervisor. Check `state-watch.log`; on expiry, reconnect in a terminal with `state watch engineering | tee -a /absolute/run/state-watch.jsonl` (explicit server as above). The new ready marker begins a new snapshot, not historical replay. Mark gaps as unobserved, even if the contract closed. Events contain metadata, not historical values. All 25 campaign runs (6 to 8 revisions each) were captured completely, but those runs were short; completeness for long runs or reconnects is not established.
- **Recovery:** read the current contract and receipts. State update and notification are separate durable operations; never blindly resubmit uncertain work. Retry only the identical intended submission using the same stable key and payload when safe. Correlate IDs within the run's storage; deterministic IDs may repeat across independent daemons. See [actor-owned recovery limitations](../discussion-team/README.md#actor-owned-contract-direct-handovers).
- **Shutdown:** use the printed stop command once against the current live run. It verifies recorded process identities and reports survivors; it rejects old PID-only records. Foreground terminals/Ctrl-C are the simple alternative. The reported timeout/pipeline shutdown could not be reproduced ([SA2](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7321668282)); do not assume the cause. Never delete active storage or reuse archived PID records.

## Reproducibility

Use [REPORT.md](REPORT.md) for each trial, retaining failed starts as well as successes. Compare repeated identical objectives first, then representative bug fixes, features, documentation and refactors in other repositories. Freeze the contract and runtime across the initial campaign. Record engineering outcome and methodological compliance separately; one successful run is not proof of reliable contract fulfilment. Do not force rework or retrospectively repair evidence. See [EXPERIMENTS.md](EXPERIMENTS.md).

For a bounded A/B comparison of free versus contract-driven repository-team runs, see [COMPARISON.md](COMPARISON.md).
