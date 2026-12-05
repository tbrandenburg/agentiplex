#!/usr/bin/env bash
# CI-only free inference selection, before any collaboration is admitted.
set -euo pipefail
umask 077
kilo_model=nvidia/nemotron-3.5-super-vl:free

case "${1:-}" in
  select)
    root=$(mktemp -d)
    trap 'rm -rf "$root"' EXIT
    go build -mod=readonly -o "$root/probe" ./tests/mixedactor
    provider=opencode
    code=0
    env -i PATH="$PATH" LANG=C.UTF-8 "$root/probe" --probe-acp --probe-provider opencode || code=$?
    if [[ "$code" == 75 ]]; then
      provider=kilo
      code=0
      env -i PATH="$PATH" LANG=C.UTF-8 "$root/probe" --probe-acp --probe-provider kilo --live-model "$kilo_model" || code=$?
    fi
    if [[ "$code" != 0 ]]; then
      echo "Free inference NOT VERIFIED (probe exit $code); no team activated" >&2
      exit 1
    fi
    echo "provider=$provider" >> "$GITHUB_OUTPUT"
    echo "Selected free provider: $provider"
    ;;
  configure)
    # Preserve the committed workspace configuration, including MCP and policies.
    # Only the selected free model/provider changes in the disposable workspace.
    case "$2" in
      opencode) cat "$3" ;;
      kilo)
        jq --arg model "$kilo_model" '
          .model="kilo/nemotron" |
          .providers.kilo={package:"@opencode/ai/providers/openai-compatible",settings:{baseURL:"https://ai-gateway.kilo.ai/api/v1"},models:{nemotron:{modelID:$model}}}
        ' "$3"
        ;;
      *) echo "Invalid free provider" >&2; exit 1 ;;
    esac
    ;;
  *) echo "usage: $0 select | configure PROVIDER CONFIG" >&2; exit 1 ;;
esac
