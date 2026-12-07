#!/usr/bin/env bash
# One public, credential-free A2A request; no model or orchestration.
set -euo pipefail

out=${1:?usage: bash examples/public-a2a/run.sh ARTIFACT_DIRECTORY}
mkdir -p "$out"
out=$(realpath "$out")
work=$(mktemp -d)
pid=
id=
ready=0
cli=(agentiplex --server http://127.0.0.1:19080)
cleanup() {
  local status=$?
  set +e
  if [[ "$ready" == 1 ]]; then
    timeout 10s "${cli[@]}" messages list > "$out/messages.json"
    timeout 10s "${cli[@]}" events > "$out/events.jsonl"
    if [[ -n "$id" ]]; then
      timeout 10s "${cli[@]}" messages status "$id" > "$out/delivery-status.json"
    fi
  fi
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  fi
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT

cat > "$work/heym.yaml" <<'EOF'
delivery:
  allowed_origins: ["https://heym.run"]
EOF
agentiplex --version
agentiplexd --version
agentiplexd --config "$work/heym.yaml" --listen 127.0.0.1:19080 \
  --storage "$work/storage" > "$out/daemon.log" 2>&1 &
pid=$!
# Confirm this daemon started before using its port.
for _ in {1..30}; do
  kill -0 "$pid"
  if grep -q 'agentiplexd ready' "$out/daemon.log" &&
    curl -fsS --max-time 1 http://127.0.0.1:19080/readyz > "$out/ready.json" 2>/dev/null; then
    ready=1
    break
  fi
  sleep 1
done
test "$ready" = 1

"${cli[@]}" register heym https://heym.run > "$out/registration.json"
jq -e '.card' "$out/registration.json" > "$out/agent-card.json"
"${cli[@]}" discover > "$out/discovery.json"
jq -e 'any(.[]; .id == "heym" and ((.metadata.skills // .card.skills) | length > 0))' "$out/discovery.json"

# Submit once, retain the receipt, then attach to that same durable delivery.
"${cli[@]}" send heym "What is Heym?" > "$out/admission.json"
id=$(jq -er '.id | select(type == "string" and length > 0)' "$out/admission.json")
echo "Admitted delivery: $id"
# Bound this CI observer only, not the remote task; never retry the submission.
timeout 90s "${cli[@]}" messages wait "$id" --json > "$out/delivery.json"
jq '.result' "$out/delivery.json" > "$out/response.json"
jq -e --arg id "$id" '
  .id == $id and .target == "heym" and .state == "completed"
  and any(.result.parts[]?; ((.text // "") | length > 0) or .data != null)
' "$out/delivery.json"
jq '{id, target, state, attempts, contextId}' "$out/delivery.json"
