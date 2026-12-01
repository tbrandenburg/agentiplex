#!/usr/bin/env bash
# Convenience only: prepare the approved instance, start/register native processes.
# No agent scheduling, worktree provisioning, or contract repair.
set -euo pipefail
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
for tool in agentiplex agentiplexd opencode opencode-a2a-lite bun node git gh curl ss setsid; do
  command -v "$tool" >/dev/null || { echo "Missing tool: $tool" >&2; exit 2; }
done
# Do not silently replace another operator's inline configuration.
[[ -z ${OPENCODE_CONFIG_CONTENT:-} ]] || { echo 'OPENCODE_CONFIG_CONTENT already set; merge the settings and use the native commands in README.md instead.' >&2; exit 2; }
for port in 8080 8001 8002 8003 8004; do
  [[ -z $(ss -H -ltn "sport = :$port") ]] || { echo "Port $port already in use; settle/stop the previous team first." >&2; exit 2; }
done
gh auth status
mkdir -p ./engineering
W=$(cd ./engineering && pwd -P)
mkdir -p "$W/repositories" "$W/worktrees" "$W/state"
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
    while read -r pid; do kill -- "-$pid" 2>/dev/null || true; done <"$RUN/pids"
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
server=http://127.0.0.1:8080
setsid agentiplexd --mcp --storage "$RUN/jetstream" </dev/null >"$RUN/daemon.log" 2>&1 &
pid=$!; echo "$pid" >>"$RUN/pids"
ready "$server/readyz" "$pid" "$RUN/daemon.log" 60

config='{"model":"github-copilot/claude-sonnet-5.5","mcp":{"agentiplex":{"type":"remote","url":"http://127.0.0.1:8080/mcp","timeout":2700000}}}'
gateway() {
  local role=$1 port=$2 pid
  echo "Starting $role on $port (wait for native-role readiness)"
  OPENCODE_CONFIG_CONTENT="$config" setsid opencode-a2a-lite \
    --name "$role" --port "$port" --workspace "$W" --access inherit \
    --system-prompt-file "$RUN/$role.md" </dev/null >"$RUN/$role.log" 2>&1 &
  pid=$!; echo "$pid" >>"$RUN/pids"
  ready "http://127.0.0.1:$port/.well-known/agent-card.json" "$pid" "$RUN/$role.log" 150
  agentiplex --server "$server" register "$role" "http://127.0.0.1:$port" >/dev/null
}
gateway orchestrator 8001
gateway developer 8002
gateway tester 8003
gateway reviewer 8004
agentiplex --server "$server" state put engineering contract --file "$RUN/contract.md" --revision 0
trap - EXIT INT TERM
printf '\nTeam ready. Review the instance: %q\n' "$RUN/contract.md"
printf 'Capture revisions in another terminal before submitting:\n  agentiplex --server %q state watch engineering | tee %q\n' "$server" "$RUN/state-watch.jsonl"
printf 'Capture events separately:\n  agentiplex --server %q events --follow --after 0 | tee %q\n' "$server" "$RUN/events.jsonl"
printf 'Submit once (initial delivery only):\n  agentiplex --server %q send orchestrator %q --idempotency-key engineering-objective --wait\n' "$server" "$objective"
printf 'After all work settles, stop once while these processes are still running:\n  bash %q %q\n' "$EX/../down.sh" "$RUN"
