#!/usr/bin/env bash
# Start a local team and record its work. The operator submits the objective.
set -euo pipefail
set +m  # Keep setsid's process ID as the session/group leader.
umask 077

EXAMPLE=$(cd "$(dirname "$0")" && pwd -P)
SERVER=http://127.0.0.1:8080

fail() {
  echo "$*" >&2
  exit 1
}
if [[ ${1:-} == --help || $# != 1 ]]; then
  echo "Usage: ACCEPT_INHERITED_ACCESS=yes bash $EXAMPLE/up.sh 'Resolve issue #272 in the GitHub repository tbrandenburg/playground.'"
  if [[ ${1:-} == --help ]]; then exit 0; fi
  exit 2
fi
[[ ${ACCEPT_INHERITED_ACCESS:-} == yes ]] || fail 'Inherited access exposes local credentials and tools. Use a trusted disposable host and set ACCEPT_INHERITED_ACCESS=yes.'
[[ $(uname -s) == Linux ]] || fail 'Inherit mode requires Linux.'
objective=$1
if [[ ! $objective =~ [^[:space:]] || $objective == *$'\n'* || $objective == *$'\r'* ]]; then
  fail 'Provide a nonempty one-line objective.'
fi

# Check prerequisites and ports before starting anything.
for tool in agentiplex agentiplexd opencode opencode-a2a-lite bun node git gh curl ss setsid ps awk grep sha256sum; do
  command -v "$tool" >/dev/null || fail "Missing tool: $tool"
done
gh auth status
for port in 8080 8001 8002 8003 8004; do
  listeners=$(ss -H -ltn "sport = :$port")
  [[ -z $listeners ]] || fail "Port $port in use. Settle and stop the previous team first."
done

# Prepare the workspace and a fresh run directory.
mkdir -p engineering/{repositories,worktrees,state}
WORKSPACE=$(cd engineering && pwd -P)
if [[ $WORKSPACE == *$'\n'* || $WORKSPACE == *$'\r'* ]]; then
  fail 'Use a workspace path without line breaks.'
fi
RUN=$(mktemp -d "$WORKSPACE/state/run.XXXXXX")
echo "Run directory: $RUN"
cp "$EXAMPLE/REPORT.md" "$RUN/REPORT.md"

# Use native OpenCode config. Never replace an existing config file.
if [[ -e "$WORKSPACE/opencode.json" || -L "$WORKSPACE/opencode.json" ||
      -e "$WORKSPACE/opencode.jsonc" || -L "$WORKSPACE/opencode.jsonc" ]]; then
  echo 'Using existing workspace configuration. Verify model and MCP settings.'
else
  (set -o noclobber; cat "$EXAMPLE/opencode.json" > "$WORKSPACE/opencode.json")
fi
if [[ -n ${OPENCODE_CONFIG_CONTENT:-} ]]; then
  echo 'Existing inline OpenCode configuration takes precedence. Verify its settings.'
fi

# Copy the template and replace its two placeholder lines literally.
cp "$EXAMPLE/contract.md" "$RUN/template.md"
printf '%s' "$objective" > "$RUN/objective.txt"
if [[ $(grep -Fxc '{{OBJECTIVE}}' "$RUN/template.md") != 1 ||
      $(grep -Fxc '**Engineering root:** {{ENGINEERING_ROOT}}<br>' "$RUN/template.md") != 1 ]]; then
  fail 'Expected exactly one objective line and one engineering root line.'
fi
while IFS= read -r line || [[ -n $line ]]; do
  case "$line" in
    '{{OBJECTIVE}}') printf '%s\n' "$objective" ;;
    '**Engineering root:** {{ENGINEERING_ROOT}}<br>') printf '**Engineering root:** %s<br>\n' "$WORKSPACE" ;;
    *) printf '%s\n' "$line" ;;
  esac
done < "$RUN/template.md" > "$RUN/contract.md"
[[ $(wc -c < "$RUN/contract.md") -le 16384 ]] || fail 'Contract exceeds the 16 KiB shared-state limit.'
for role in orchestrator developer tester reviewer; do
  cat "$EXAMPLE/roles/common.md" "$EXAMPLE/roles/$role.md" > "$RUN/$role.md"
done

# Record inputs and versions for repeatability (not credentials or config contents).
{
  date -u
  for tool in agentiplex agentiplexd opencode opencode-a2a-lite bun node git gh; do
    echo "$tool:"
    "$tool" --version
  done
  if [[ -n ${OPENCODE_CONFIG_CONTENT:-} ]]; then echo 'Inline config present: yes'; else echo 'Inline config present: no'; fi
  echo 'Input SHA-256:'
  (cd "$RUN" && sha256sum objective.txt template.md contract.md orchestrator.md developer.md tester.md reviewer.md)
  for config in "$WORKSPACE/opencode.json" "$WORKSPACE/opencode.jsonc"; do
    if [[ -f $config ]]; then sha256sum "$config"; fi
  done
} > "$RUN/versions.txt"

# Keep process identities for the shared stop helper. Clean up failed starts only.
: > "$RUN/pids"
record_process() {
  LC_ALL=C TZ=UTC ps -o pid=,lstart= -p "$1" >> "$RUN/pids"
}
cleanup_on_failure() {
  if [[ $? != 0 ]]; then
    echo "Startup failed. Evidence retained at $RUN" >&2
    bash "$EXAMPLE/../down.sh" "$RUN" || echo 'Inspect remaining processes before restarting.' >&2
  fi
}
trap cleanup_on_failure EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Record a started process and wait for its HTTP endpoint.
record_and_wait() {
  local pid=$1 url=$2 logfile=$3 attempts=$4
  local attempt
  record_process "$pid"
  echo "Waiting for $url"
  for ((attempt=1; attempt<=attempts; attempt++)); do
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    if curl --noproxy '*' -fs --max-time 2 -o /dev/null "$url"; then return 0; fi
    sleep 2
  done
  echo "Not ready: $url. See $logfile" >&2
  tail -n 15 "$logfile" >&2 || true
  return 1
}

# Start Agentiplex.
setsid agentiplexd --listen 127.0.0.1:8080 --broker-mode embedded --mcp \
  --storage "$RUN/jetstream" </dev/null > "$RUN/daemon.log" 2>&1 &
record_and_wait "$!" "$SERVER/readyz" "$RUN/daemon.log" 60

# Start and register the four agents. Keep startup sequential until validated.
setsid opencode-a2a-lite --name orchestrator --port 8001 --access inherit \
  --workspace "$WORKSPACE" --system-prompt-file "$RUN/orchestrator.md" \
  </dev/null > "$RUN/orchestrator.log" 2>&1 &
record_and_wait "$!" http://127.0.0.1:8001/.well-known/agent-card.json "$RUN/orchestrator.log" 150
agentiplex --server "$SERVER" register orchestrator http://127.0.0.1:8001

setsid opencode-a2a-lite --name developer --port 8002 --access inherit \
  --workspace "$WORKSPACE" --system-prompt-file "$RUN/developer.md" \
  </dev/null > "$RUN/developer.log" 2>&1 &
record_and_wait "$!" http://127.0.0.1:8002/.well-known/agent-card.json "$RUN/developer.log" 150
agentiplex --server "$SERVER" register developer http://127.0.0.1:8002

setsid opencode-a2a-lite --name tester --port 8003 --access inherit \
  --workspace "$WORKSPACE" --system-prompt-file "$RUN/tester.md" \
  </dev/null > "$RUN/tester.log" 2>&1 &
record_and_wait "$!" http://127.0.0.1:8003/.well-known/agent-card.json "$RUN/tester.log" 150
agentiplex --server "$SERVER" register tester http://127.0.0.1:8003

setsid opencode-a2a-lite --name reviewer --port 8004 --access inherit \
  --workspace "$WORKSPACE" --system-prompt-file "$RUN/reviewer.md" \
  </dev/null > "$RUN/reviewer.log" 2>&1 &
record_and_wait "$!" http://127.0.0.1:8004/.well-known/agent-card.json "$RUN/reviewer.log" 150
agentiplex --server "$SERVER" register reviewer http://127.0.0.1:8004

# Publish the initial contract, then start native observers.
agentiplex --server "$SERVER" state put engineering contract \
  --file "$RUN/contract.md" --revision 0 > "$RUN/initial-state.json"
setsid agentiplex --server "$SERVER" state watch engineering \
  </dev/null > "$RUN/state-watch.jsonl" 2> "$RUN/state-watch.log" &
watch_pid=$!
record_process "$watch_pid"
setsid agentiplex --server "$SERVER" events --follow --after 0 \
  </dev/null > "$RUN/events.jsonl" 2> "$RUN/events.log" &
events_pid=$!
record_process "$events_pid"

# Confirm the initial state snapshot and event capture before printing submission.
observed=no
for ((attempt=1; attempt<=30; attempt++)); do
  if ! kill -0 "$watch_pid" "$events_pid" 2>/dev/null; then break; fi
  if grep -Fxq '{"operation":"ready"}' "$RUN/state-watch.jsonl" && [[ -s "$RUN/events.jsonl" ]]; then
    observed=yes
    break
  fi
  sleep 1
done
[[ $observed == yes ]] || fail "Observation startup failed. See observer logs in $RUN. No work submitted."
trap - EXIT INT TERM

# Print native commands; do not submit or decide when the contract is complete.
echo
echo 'Team registered; capture started. Model/MCP execution is not yet verified.'
echo 'Run the following sections separately, in order.'
printf 'cd %q\n' "$RUN"
cat <<'COMMANDS'

# Review the initial contract, then submit once if approved.
cat contract.md
agentiplex --server http://127.0.0.1:8080 send orchestrator --file objective.txt --idempotency-key engineering-objective --wait

# Inspect progress (the send wait covers only the first delivery).
# Dashboard: http://127.0.0.1:8080/ui/
agentiplex --server http://127.0.0.1:8080 state get engineering contract
agentiplex --server http://127.0.0.1:8080 messages list

# When settled, save evidence and complete REPORT.md before stopping.
agentiplex --server http://127.0.0.1:8080 state get engineering contract > final-state.json
agentiplex --server http://127.0.0.1:8080 messages list > deliveries.json
COMMANDS
printf 'bash %q .\n' "$EXAMPLE/../down.sh"
echo '# State watch expires after five minutes. Check observer logs and record gaps (see README).'
