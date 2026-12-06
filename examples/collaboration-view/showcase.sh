#!/usr/bin/env bash
# Build the public replay and generate synthetic marketing media only.
set -Eeuo pipefail
cd "$(dirname "$0")"
out=$(realpath -m "$1")
mkdir -p "$out/review" "$out/site/agentiplex"
pids=()
cleanup() {
  local status=$?
  trap - EXIT
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
wait_http() {
  local url=$1 pid=$2
  for _ in $(seq 1 80); do
    kill -0 "$pid"
    if curl --noproxy '*' -fsS "$url" >/dev/null 2>&1; then return 0; fi
    sleep .25
  done
  echo "Timed out: $url" >&2
  return 1
}
corepack pnpm build
cp -R dist/. "$out/site/agentiplex/"
python3 -m http.server 4173 --bind 127.0.0.1 --directory "$out/site" >"$out/review/static.log" 2>&1 &
pids+=("$!")
wait_http http://127.0.0.1:4173/agentiplex/ "$!"
node browser-review.mjs "$out/review" public
node node_modules/vite/bin/vite.js >"$out/review/vite.log" 2>&1 &
pids+=("$!")
wait_http http://127.0.0.1:5173/ "$!"
node browser-review.mjs "$out/review" record-replay
for file in marketing-replay.mp4 marketing-replay.gif; do
  test -s "$out/review/$file"
  cp "$out/review/$file" "$out/site/agentiplex/$file"
done
touch "$out/site/agentiplex/.nojekyll"
