#!/usr/bin/env bash
# Convenience only: prepare the approved instance, start/register native processes.
# No agent scheduling, worktree provisioning, or contract repair.
set -euo pipefail
set +m # setsid must not fork a new group leader because of shell job control
umask 077
EX=$(cd "$(dirname "$0")" && pwd -P)
usage() {
  printf '%s\n' "Usage: ACCEPT_INHERITED_ACCESS=yes bash $EX/up.sh 'Resolve issue #123 in the GitHub repository owner/project.'" \
    'Creates ./engineering in your current directory. Use a disposable trusted Linux host/workspace.' \
    'Starts the team and publishes the contract; prints the native submission command.'
}
if [[ ${1:-} == --help ]]; then usage; exit 0; fi
[[ $# == 1 && -n $1 ]] || { usage >&2; exit 2; }
[[ ${ACCEPT_INHERITED_ACCESS:-} == yes ]] || { echo 'Inherited native access exposes your local tools, credentials and permissions; set ACCEPT_INHERITED_ACCESS=yes only on a trusted host.' >&2; exit 2; }
[[ $(uname -s) == Linux ]] || { echo 'Inherit mode requires Linux.' >&2; exit 2; }
for tool in agentiplex agentiplexd opencode opencode-a2a-lite bun node git gh curl ss setsid ps awk; do
  command -v "$tool" >/dev/null || { echo "Missing tool: $tool" >&2; exit 2; }
done
for port in 8080 8001 8002 8003 8004; do
  [[ -z $(ss -H -ltn "sport = :$port") ]] || { echo "Port $port already in use; settle/stop the previous team first." >&2; exit 2; }
done
# Prepare a fresh local workspace and run directory.
gh auth status
mkdir -p ./engineering
W=$(cd ./engineering && pwd -P)
mkdir -p "$W/repositories" "$W/worktrees" "$W/state"
# Native workspace config: never replace an operator-owned JSON/JSONC file.
if [[ ! -e "$W/opencode.json" && ! -L "$W/opencode.json" && ! -e "$W/opencode.jsonc" && ! -L "$W/opencode.jsonc" ]]; then
  (set -o noclobber; cat "$EX/opencode.json" >"$W/opencode.json")
else
  echo "Using existing OpenCode workspace configuration in $W; verify model and Agentiplex MCP settings."
fi
if [[ -n ${OPENCODE_CONFIG_CONTENT:-} ]]; then
  echo "Existing OPENCODE_CONFIG_CONTENT takes precedence; verify its model and Agentiplex MCP settings locally."
fi
RUN=$(mktemp -d "$W/state/run.XXXXXX")
objective=$1
# Literal substitutions (no sed delimiter/ampersand interpretation). Fail before starting.
node -e '
const fs = require("node:fs");
const [file, objective, root] = process.argv.slice(1);
if (!objective.trim() || /[\r\n]/.test(objective+root)) throw Error("Expected a nonempty one-line objective and root");
let s = fs.readFileSync(file, "utf8");
for (const [token, value] of [["{{OBJECTIVE}}", objective], ["{{ENGINEERING_ROOT}}", root]]) {
  if (s.split(token).length !== 2) throw Error("Expected exactly one " + token);
  s = s.replace(token, () => value);
}
if (!s.trim() || Buffer.byteLength(s, "utf8") > 16384) throw Error("Invalid contract size");
process.stdout.write(s);
' "$EX/contract.md" "$objective" "$W" >"$RUN/contract.md"
cp "$EX/contract.md" "$RUN/template.md"
for role in orchestrator developer tester reviewer; do
  cat "$EX/roles/common.md" "$EX/roles/$role.md" >"$RUN/$role.md"
done
printf 'Run directory: %s\n' "$RUN"
: >"$RUN/pids"
# Only our own freshly created process groups; no objective has been submitted.
cleanup_on_failure() {
  local status=$?
  if (( status != 0 )); then
    echo "Startup failed; logs and state retained at $RUN" >&2
    bash "$EX/../down.sh" "$RUN" || echo "Check remaining processes for $RUN before restarting." >&2
  fi
}
trap cleanup_on_failure EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
ready() {
  local url=$1 pid=$2 logfile=$3 attempts=$4
  for ((i=0;i<attempts;i++)); do
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    if curl --noproxy '*' -fs --max-time 2 -o /dev/null "$url"; then return 0; fi
    sleep 2
  done
  echo "Not ready: $url; see $logfile" >&2
  tail -n 15 "$logfile" >&2 || true
  return 1
}
# Start the middleware first.
server=http://127.0.0.1:8080
setsid agentiplexd --mcp --storage "$RUN/jetstream" </dev/null >"$RUN/daemon.log" 2>&1 &
pid=$!; LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$pid" >>"$RUN/pids"
ready "$server/readyz" "$pid" "$RUN/daemon.log" 60

# Start sequentially; a card confirms startup/role validation, not model or MCP execution.
echo "Starting orchestrator on 8001"
setsid opencode-a2a-lite \
  --name orchestrator --port 8001 --workspace "$W" --access inherit \
  --system-prompt-file "$RUN/orchestrator.md" </dev/null >"$RUN/orchestrator.log" 2>&1 &
pid=$!; LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$pid" >>"$RUN/pids"
ready "http://127.0.0.1:8001/.well-known/agent-card.json" "$pid" "$RUN/orchestrator.log" 150
agentiplex --server "$server" register orchestrator http://127.0.0.1:8001

echo "Starting developer on 8002"
setsid opencode-a2a-lite \
  --name developer --port 8002 --workspace "$W" --access inherit \
  --system-prompt-file "$RUN/developer.md" </dev/null >"$RUN/developer.log" 2>&1 &
pid=$!; LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$pid" >>"$RUN/pids"
ready "http://127.0.0.1:8002/.well-known/agent-card.json" "$pid" "$RUN/developer.log" 150
agentiplex --server "$server" register developer http://127.0.0.1:8002

echo "Starting tester on 8003"
setsid opencode-a2a-lite \
  --name tester --port 8003 --workspace "$W" --access inherit \
  --system-prompt-file "$RUN/tester.md" </dev/null >"$RUN/tester.log" 2>&1 &
pid=$!; LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$pid" >>"$RUN/pids"
ready "http://127.0.0.1:8003/.well-known/agent-card.json" "$pid" "$RUN/tester.log" 150
agentiplex --server "$server" register tester http://127.0.0.1:8003

echo "Starting reviewer on 8004"
setsid opencode-a2a-lite \
  --name reviewer --port 8004 --workspace "$W" --access inherit \
  --system-prompt-file "$RUN/reviewer.md" </dev/null >"$RUN/reviewer.log" 2>&1 &
pid=$!; LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$pid" >>"$RUN/pids"
ready "http://127.0.0.1:8004/.well-known/agent-card.json" "$pid" "$RUN/reviewer.log" 150
agentiplex --server "$server" register reviewer http://127.0.0.1:8004

# Publish the approved contract. The operator submits the objective separately.
agentiplex --server "$server" state put engineering contract --file "$RUN/contract.md" --revision 0
trap - EXIT INT TERM
printf '\nTeam registered (cards reachable; inference/MCP not yet verified). Review the instance: %q\n' "$RUN/contract.md"
printf 'Capture revisions in another terminal before submitting:\n  agentiplex --server %q state watch engineering | tee %q\n' "$server" "$RUN/state-watch.jsonl"
printf 'Capture events separately:\n  agentiplex --server %q events --follow --after 0 | tee %q\n' "$server" "$RUN/events.jsonl"
printf 'Submit once (initial delivery only):\n  agentiplex --server %q send orchestrator %q --idempotency-key engineering-objective --wait\n' "$server" "$objective"
printf 'After all work settles, stop once while these processes are still running:\n  bash %q %q\n' "$EX/../down.sh" "$RUN"
