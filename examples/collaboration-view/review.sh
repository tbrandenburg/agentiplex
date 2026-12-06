#!/usr/bin/env bash
# Capture both the offline story and actual provider-free engineering demo.
set -Eeuo pipefail
cd "$(dirname "$0")/../.."
out=$(realpath -m "$1")
mkdir -p "$out"
command -v ffmpeg >/dev/null
command -v ffprobe >/dev/null
# Start the already-installed Vite executable directly so the shell owns its PID.
(cd examples/collaboration-view && exec node node_modules/vite/bin/vite.js) >"$out/vite.log" 2>&1 &
vite_pid=$!
cleanup() {
  local status=$?
  trap - EXIT
  kill "$vite_pid" 2>/dev/null || true
  wait "$vite_pid" 2>/dev/null || true
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
ready=false
for _ in $(seq 1 80); do
  kill -0 "$vite_pid"
  if curl --noproxy '*' -fsS http://127.0.0.1:5173/ >/dev/null 2>&1; then ready=true; break; fi
  sleep .25
done
$ready
# Check the replay before any daemon or simulated endpoint exists.
node examples/collaboration-view/browser-review.mjs "$out" replay
node examples/collaboration-view/browser-review.mjs "$out" record-replay
bash examples/engineering-team/demo.sh --check --browser-check --collaboration-review "$out" 2>&1 | tee "$out/engineering-demo.log"
