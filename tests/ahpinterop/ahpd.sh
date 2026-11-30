#!/usr/bin/env bash
# Test-only, private configuration and pinned npm package versions.
set -euo pipefail
mode="${1:-}"
case "$mode" in contract|live|provider|mixed|mixed-live) ;; *) echo "usage: $0 contract|live|provider|mixed|mixed-live" >&2; exit 2;; esac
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
  # pipefail preserves any actual test failure; only the exact initial
  # HTTP 429 skip can suppress the subsequent live native step.
  (cd tests/ahpinterop && go test -mod=readonly -count=1 -v -timeout 4m -run '^TestKiloAnonymousInference$') | tee "$scratch/provider.log"
  if grep -Fq 'Kilo initial anonymous probe HTTP 429; live native execution not started' "$scratch/provider.log" &&
     grep -Fq -- '--- SKIP: TestKiloAnonymousInference ' "$scratch/provider.log"; then
    echo "Live inference NOT VERIFIED: initial anonymous Kilo HTTP 429."
    if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
      echo "rate_limited=true" >> "$GITHUB_OUTPUT"
    fi
    if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
      echo "**Live inference skipped (not verified):** initial anonymous Kilo probe returned HTTP 429. No native turn was submitted. Deterministic contract remains required." >> "$GITHUB_STEP_SUMMARY"
    fi
  elif ! grep -Fq -- '--- PASS: TestKiloAnonymousInference ' "$scratch/provider.log"; then
    echo "Unexpected provider probe outcome" >&2
    exit 1
  fi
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
if [[ "$mode" == mixed || "$mode" == mixed-live ]]; then
  test "$(opencode --version)" = 'opencode v2.4.1'
  go build -mod=readonly -o "$AHPD_TEST_RECEIVER" ./tests/mixedactor
  if [[ "$mode" == mixed-live ]]; then
    (cd tests/ahpinterop && go test -mod=readonly -race -count=1 -v -timeout 16m -run '^TestMixedProtocolLive$') | tee "$scratch/live.log"
    if grep -Fq -- '--- SKIP: TestMixedProtocolLive ' "$scratch/live.log"; then
      if ! grep -Eq 'Kilo initial anonymous probe HTTP 429; live native execution not started|Live mixed collaboration NOT VERIFIED: confirmed initial isolated OpenCode and Kilo quota/rate limits; no team activation' "$scratch/live.log"; then
        echo "Unexpected live skip" >&2
        exit 1
      fi
      echo "Real-model mixed collaboration NOT VERIFIED: confirmed initial provider limit."
      if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
        echo "**Mixed live collaboration skipped (not verified):** initial provider quota/rate limit, before team activation." >> "$GITHUB_STEP_SUMMARY"
      fi
    elif ! grep -Fq -- '--- PASS: TestMixedProtocolLive ' "$scratch/live.log"; then
      echo "Unexpected live test outcome" >&2
      exit 1
    fi
  else
    (cd tests/ahpinterop && go test -mod=readonly -race -count=1 -v -timeout 8m -run '^TestMixedProtocolCollaboration$')
  fi
else
  go build -mod=readonly -o "$AHPD_TEST_RECEIVER" ./examples/simulated-agent
  (cd tests/ahpinterop && go test -mod=readonly -race -count=1 -v -timeout 7m -run '^TestAhpdPiNativeInference$')
fi
