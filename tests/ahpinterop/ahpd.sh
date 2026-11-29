#!/usr/bin/env bash
# Test-only, private configuration and pinned npm package versions.
set -euo pipefail
mode="${1:-}"
case "$mode" in contract|live|provider) ;; *) echo "usage: $0 contract|live|provider" >&2; exit 2;; esac
repo="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$repo"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
version=0.16.0-rc.2
export AHPD_TEST_MODE="$mode"
export AHPD_TEST_CONFIG_HOME="$scratch/config"
export AHPD_TEST_BIN="$AHPD_TEST_CONFIG_HOME/ahpd/node_modules/.bin/ahpd"
export AHPD_TEST_DAEMON="$scratch/agentiplexd"
export AHPD_TEST_CLI="$scratch/agentiplex"
export AHPD_TEST_RECEIVER="$scratch/simulated-agent"
mkdir -p "$AHPD_TEST_CONFIG_HOME/ahpd"
if [[ "$mode" == provider ]]; then
  export AHPD_TEST_MODE=live
  (cd tests/ahpinterop && go test -mod=readonly -count=1 -v -timeout 4m -run '^TestKiloAnonymousInference$')
  exit
fi
npm install --prefix "$AHPD_TEST_CONFIG_HOME/ahpd" --no-audit --no-fund --save-exact \
  "@ahpd/server@$version" "@ahpd/agent-pi@$version" "@ahpd/sdk@$version" \
  "@earendil-works/pi-coding-agent@1.7.0" "@earendil-works/pi-ai@1.7.0" "pi-mcp-adapter@7.0.1"
npm ls --prefix "$AHPD_TEST_CONFIG_HOME/ahpd" --depth=0
npm ls --prefix "$AHPD_TEST_CONFIG_HOME/ahpd" @earendil-works/pi-coding-agent @earendil-works/pi-ai
test -x "$AHPD_TEST_BIN"
make dashboard-assets
go build -mod=readonly -o "$AHPD_TEST_DAEMON" ./cmd/agentiplexd
go build -mod=readonly -o "$AHPD_TEST_CLI" ./cmd/agentiplex
go build -mod=readonly -o "$AHPD_TEST_RECEIVER" ./examples/simulated-agent
(cd tests/ahpinterop && go test -mod=readonly -race -count=1 -v -timeout 7m -run '^TestAhpdPiNativeInference$')
