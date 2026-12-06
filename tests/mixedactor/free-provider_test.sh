#!/usr/bin/env bash
# Deterministic contract of the shared selector; no model calls or credentials.
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/free-provider.sh"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
cat > "$root/probe" <<'PROBE'
#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
[[ "$1" == --probe-acp && "$2" == --probe-provider ]]
provider="$3"
printf '%s\n' "$provider" >> calls
if [[ "$provider" == kilo ]]; then
  [[ "$4" == --live-model && "$5" == nvidia/nemotron-3.5-super-vl:free ]]
fi
case "$(cat "$provider")" in
  pass) echo "$provider isolated native ACP probe passed" ;;
  limit) echo "$provider initial isolated ACP probe provider.free-limit or provider.rate-limit"; exit 75 ;;
  wrong-marker) echo 'not a quota diagnostic'; exit 75 ;;
  wrong-success) echo 'not verified' ;;
  error) exit 1 ;;
  *) exit 2 ;;
esac
PROBE
chmod 700 "$root/probe"
check() {
  local name="$1" first="$2" second="$3" expected="$4" selected="$5" calls="$6" status=0 output
  printf '%s\n' "$first" > "$root/opencode"
  printf '%s\n' "$second" > "$root/kilo"
  : > "$root/calls"; : > "$root/output"
  output=$(GITHUB_OUTPUT="$root/output" bash "$script" select "$root/probe") || status=$?
  [[ "$status" == "$expected" && "$output" == "$selected" ]]
  [[ "$(paste -sd, "$root/calls")" == "$calls" ]]
  if [[ -n "$selected" ]]; then
    [[ "$(cat "$root/output")" == "provider=$selected" ]]
  else
    [[ ! -s "$root/output" ]]
  fi
  echo "PASS: $name"
}
check primary pass error 0 opencode opencode
check fallback limit pass 0 kilo opencode,kilo
check both-limited limit limit 75 '' opencode,kilo
check unrelated-error error pass 1 '' opencode
check unverified-limit wrong-marker pass 1 '' opencode
check unverified-success wrong-success pass 1 '' opencode
check fallback-error limit error 1 '' opencode,kilo
printf '%s\n' '{"mcp":{"servers":{"agentiplex":{"url":"http://localhost/mcp"}}},"agents":{"lead":{"permissions":[{"effect":"deny"}]}},"providers":{"other":{} }}' > "$root/config.json"
for provider in opencode kilo; do
  bash "$script" configure "$provider" "$root/config.json" > "$root/selected.json"
  jq -e --slurpfile original "$root/config.json" 'del(.model,.providers.kilo) == $original[0]' "$root/selected.json" >/dev/null
  if [[ "$provider" == opencode ]]; then
    jq -e '.model == {providerID:"opencode",model:"big-pickle"}' "$root/selected.json" >/dev/null
  else
    jq -e '.model == "kilo/nemotron" and .providers.kilo.models.nemotron.modelID == "nvidia/nemotron-3.5-super-vl:free"' "$root/selected.json" >/dev/null
  fi
done
echo 'PASS: selected configuration preserves MCP, role permissions and unrelated providers'
