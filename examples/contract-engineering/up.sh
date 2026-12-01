#!/usr/bin/env bash
# Convenience only: prepare the approved instance, start/register native processes,
# and capture passive observations. No agent scheduling or contract repair.
set -euo pipefail
set +m # setsid must not fork a new group leader because of shell job control
umask 077
EX=$(cd "$(dirname "$0")" && pwd -P)
usage() {
  printf '%s\n' "Usage: ACCEPT_INHERITED_ACCESS=yes bash $EX/up.sh 'Resolve issue #272 in the GitHub repository tbrandenburg/playground.'" \
    'Creates ./engineering in your current directory. Use a disposable trusted Linux host/workspace.' \
    'Starts the team and captures observations; prints the native submission command. Does not submit work.'
}
if [[ ${1:-} == --help ]]; then usage; exit 0; fi
[[ $# == 1 && -n $1 ]] || { usage >&2; exit 2; }
[[ ${ACCEPT_INHERITED_ACCESS:-} == yes ]] || { echo 'Inherited native access exposes your local tools, credentials and permissions; set ACCEPT_INHERITED_ACCESS=yes only on a trusted host.' >&2; exit 2; }
[[ $(uname -s) == Linux ]] || { echo 'Inherit mode requires Linux.' >&2; exit 2; }
for tool in agentiplex agentiplexd opencode opencode-a2a-lite bun node git gh curl ss setsid ps awk grep sha256sum; do
  command -v "$tool" >/dev/null || { echo "Missing tool: $tool" >&2; exit 2; }
done
for port in 8080 8001 8002 8003 8004; do
  listeners=$(ss -H -ltn "sport = :$port")
  [[ -z $listeners ]] || { echo "Port $port already in use; settle/stop the previous team first." >&2; exit 2; }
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
printf 'Run directory: %s\n' "$RUN"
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
printf '%s' "$objective" >"$RUN/objective.txt"
cp "$EX/contract.md" "$RUN/template.md"
cp "$EX/REPORT.md" "$RUN/REPORT.md"
for role in orchestrator developer tester reviewer; do
  cat "$EX/roles/common.md" "$EX/roles/$role.md" >"$RUN/$role.md"
done
# Record versions and input fingerprints, not credentials or inherited config contents.
{
  date -u '+Started: %Y-%m-%dT%H:%M:%SZ'
  for tool in agentiplex agentiplexd opencode opencode-a2a-lite bun node git gh; do
    printf '%s: ' "$tool"; "$tool" --version
  done
  printf 'Nonempty inline config present: %s\n' "$( [[ -n ${OPENCODE_CONFIG_CONTENT:-} ]] && echo yes || echo no )"
  printf '\nInput SHA-256:\n'
  (cd "$RUN" && sha256sum objective.txt template.md contract.md orchestrator.md developer.md tester.md reviewer.md)
  for config in "$W/opencode.json" "$W/opencode.jsonc"; do
    if [[ -f $config ]]; then sha256sum "$config"; fi
  done
} >"$RUN/versions.txt"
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
setsid agentiplexd --listen 127.0.0.1:8080 --broker-mode embedded --mcp --storage "$RUN/jetstream" </dev/null >"$RUN/daemon.log" 2>&1 &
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

# Publish the approved contract and start passive native observers before submission.
agentiplex --server "$server" state put engineering contract --file "$RUN/contract.md" --revision 0 >"$RUN/initial-state.json"
setsid agentiplex --server "$server" state watch engineering </dev/null >"$RUN/state-watch.jsonl" 2>"$RUN/state-watch.log" &
watch_pid=$!; LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$watch_pid" >>"$RUN/pids"
setsid agentiplex --server "$server" events --follow --after 0 </dev/null >"$RUN/events.jsonl" 2>"$RUN/events.log" &
events_pid=$!; LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$events_pid" >>"$RUN/pids"
# Wait for the state snapshot boundary and the first replayed event, not an arbitrary sleep.
for ((i=0;i<30;i++)); do
  if ! kill -0 "$watch_pid" "$events_pid" 2>/dev/null; then break; fi
  if grep -Eq '^\{"operation"[[:space:]]*:[[:space:]]*"ready"[[:space:]]*\}$' "$RUN/state-watch.jsonl" && [[ -s "$RUN/events.jsonl" ]]; then break; fi
  sleep 1
done
if ! kill -0 "$watch_pid" "$events_pid" 2>/dev/null || ! grep -Eq '^\{"operation"[[:space:]]*:[[:space:]]*"ready"[[:space:]]*\}$' "$RUN/state-watch.jsonl" || [[ ! -s "$RUN/events.jsonl" ]]; then
  echo "Observation startup failed; see $RUN/state-watch.log and events.log. No work submitted." >&2
  exit 1
fi
trap - EXIT INT TERM
printf '\nTeam registered; capture started (inference/MCP not yet verified).\nRun: %q\n' "$RUN"
printf '1. Review the approved instance:\n  cat %q\n' "$RUN/contract.md"
printf '2. Submit once (wait covers only the first delivery):\n  agentiplex --server %q send orchestrator --file %q --idempotency-key engineering-objective --wait\n' "$server" "$RUN/objective.txt"
printf '3. Observe: %s/ui/\n  agentiplex --server %q state get engineering contract\n  agentiplex --server %q messages list\n' "$server" "$server" "$server"
printf '4. When settled or investigating a failure, save snapshots:\n  agentiplex --server %q state get engineering contract > %q\n  agentiplex --server %q messages list > %q\n' "$server" "$RUN/final-state.json" "$server" "$RUN/deliveries.json"
printf '5. Complete %q; after work settles, stop this live run:\n  bash %q %q\n' "$RUN/REPORT.md" "$EX/../down.sh" "$RUN"
printf 'Capture files: %q and %q (watch expires after 5 min; see README for gaps/reconnect).\n' "$RUN/state-watch.jsonl" "$RUN/events.jsonl"
