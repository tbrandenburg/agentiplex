#!/usr/bin/env bash
# CI-only free inference selection, before any collaboration is admitted.
set -euo pipefail
umask 077
kilo_model=nvidia/nemotron-3.5-super-vl:free
repo="$(cd "$(dirname "$0")/../.." && pwd)"

# The existing native probe has a strict machine-readable result contract.
# Accept only its exact success marker, or the exact structured limit marker
# with exit 75; every other result is a failure, never a fallback.
probe_provider() {
  local provider="$1" code=0 output
  shift
  output=$(env -i PATH="$PATH" LANG=C.UTF-8 "$probe" --probe-acp --probe-provider "$provider" "$@") || code=$?
  if [[ "$code" == 0 && "$output" == "$provider isolated native ACP probe passed" ]]; then
    echo "$output" >&2
    return 0
  fi
  if [[ "$code" == 75 && "$output" == "$provider initial isolated ACP probe provider.free-limit or provider.rate-limit" ]]; then
    echo "$output" >&2
    return 75
  fi
  echo "Isolated native ACP $provider probe failed (exit $code)" >&2
  return 1
}

case "${1:-}" in
  select)
    # Optional existing probe binary for the mixed-protocol harness.
    probe="${2:-}"
    model="${3:-$kilo_model}"
    [[ "$model" == *:free && "$model" != *[[:space:]]* ]] || exit 1
    if [[ -z "$probe" ]]; then
      root=$(mktemp -d)
      trap 'rm -rf "$root"' EXIT
      probe="$root/probe"
      (cd "$repo" && go build -mod=readonly -o "$probe" ./tests/mixedactor)
    fi
    provider=opencode
    code=0
    probe_provider opencode || code=$?
    if [[ "$code" == 75 ]]; then
      provider=kilo
      code=0
      probe_provider kilo --live-model "$model" || code=$?
    fi
    if [[ "$code" != 0 ]]; then
      echo "Free inference NOT VERIFIED (probe exit $code); no team activated" >&2
      exit "$code"
    fi
    if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
      echo "provider=$provider" >> "$GITHUB_OUTPUT"
    fi
    echo "Selected free provider: $provider" >&2
    printf '%s\n' "$provider"
    ;;
  configure)
    # Preserve the committed workspace configuration, including MCP and policies.
    # Only the selected free model/provider changes in the disposable workspace.
    case "$2" in
      opencode) jq '.model={providerID:"opencode",model:"big-pickle"}' "$3" ;;
      kilo)
        jq --arg model "$kilo_model" '
          .model="kilo/nemotron" |
          .providers.kilo={package:"@opencode/ai/providers/openai-compatible",settings:{baseURL:"https://ai-gateway.kilo.ai/api/v1"},models:{nemotron:{modelID:$model}}}
        ' "$3"
        ;;
      *) echo "Invalid free provider" >&2; exit 1 ;;
    esac
    ;;
  *) echo "usage: $0 select [PROBE [FREE_KILO_MODEL]] | configure PROVIDER CONFIG" >&2; exit 1 ;;
esac
