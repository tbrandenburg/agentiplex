#!/usr/bin/env bash
# Starts a private daemon (embedded broker) and scripted lead on free loopback
# ports, runs check.mjs, and stops only the processes it started.
set -Eeuo pipefail
cd "$(dirname "$0")"
root=$(cd ../../.. && pwd)
work=$(mktemp -d "${TMPDIR:-/dev/shm}/a2a-interop.XXXXXX")
pids=()
trap 'for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; rm -rf "$work"' EXIT
free() { node -e 'const s=require("net").createServer().listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})'; }
dport=$(free); lport=$(free)
[ -d node_modules ] || npm ci --silent
(cd "$root" && go build -o "$work/agentiplexd" ./cmd/agentiplexd && go build -o "$work/agentiplex" ./cmd/agentiplex)
"$work/agentiplexd" --listen "127.0.0.1:$dport" --storage "$work/store" --mcp >"$work/daemon.log" 2>&1 & pids+=($!)
LEAD_PORT=$lport DAEMON_URL="http://127.0.0.1:$dport" node lead-agent.mjs & pids+=($!)
for _ in $(seq 50); do curl -fs "http://127.0.0.1:$dport/.well-known/agent-card.json" >/dev/null && break; sleep 0.2; done
for _ in $(seq 50); do curl -fs "http://127.0.0.1:$lport/.well-known/agent-card.json" >/dev/null && break; sleep 0.2; done
"$work/agentiplex" --server "http://127.0.0.1:$dport" register lead "http://127.0.0.1:$lport" >/dev/null
DAEMON_URL="http://127.0.0.1:$dport" node check.mjs
