#!/usr/bin/env bash
# Stop only the verified process groups of a current launcher run.
# Run with bash, never source; archived/legacy PID files are not stop authority.
set -euo pipefail
export LC_ALL=C TZ=UTC
RUN=${1:?usage: down.sh <live-run-dir>}
[[ -f "$RUN/pids" ]] || { echo "No active PID records in $RUN" >&2; exit 1; }

# Ignore zombies: they have already exited and cannot be stopped by signals.
group_alive() {
  local snapshot
  snapshot=$(ps -eo pgid=,stat=) || { echo "Cannot inspect process groups" >&2; exit 1; }
  awk -v group="$1" '$1 == group && $2 !~ /^Z/ { alive=1 } END { exit !alive }' <<<"$snapshot"
}
failed=0
groups=()
while read -r pid started; do
  if [[ ! $pid =~ ^[1-9][0-9]+$ && ! $pid =~ ^[2-9]$ ]] || [[ -z $started ]]; then
    echo "Invalid or legacy PID record; refusing to signal it" >&2
    failed=1
    continue
  fi
  if ! group_alive "$pid"; then
    continue
  fi
  # The recorded leader must still be the same process, session and group.
  # Never signal a live group whose leader is missing or has been recycled.
  if ! read -r pgid sid current < <(ps -o pgid=,sid=,lstart= -p "$pid"); then
    echo "Cannot verify group $pid; inspect it manually" >&2
    failed=1
    continue
  fi
  if [[ $pgid != "$pid" || $sid != "$pid" || $current != "$started" ]]; then
    echo "Process identity changed for $pid; refusing to signal group" >&2
    failed=1
    continue
  fi
  if kill -TERM -- "-$pid" 2>/dev/null; then
    groups+=("$pid")
  elif group_alive "$pid"; then
    echo "Could not signal group $pid" >&2
    failed=1
  fi
done < "$RUN/pids"

# Bounded observation of shutdown, not a supervisor or forced kill.
for ((i=0; i<20; i++)); do
  remaining=()
  for pid in "${groups[@]}"; do
    if group_alive "$pid"; then remaining+=("$pid"); fi
  done
  groups=("${remaining[@]}")
  (("${#groups[@]}" == 0)) && break
  sleep 1
done
if (("${#groups[@]}" != 0)); then
  echo "Still running: process groups ${groups[*]}; inspect manually" >&2
  failed=1
fi
if ((failed)); then
  echo "Shutdown incomplete; retain $RUN and inspect before restarting." >&2
  exit 1
fi
mv "$RUN/pids" "$RUN/stopped-pids"
echo "Stopped. Records retained at $RUN."
