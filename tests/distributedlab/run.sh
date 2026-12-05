#!/usr/bin/env bash
# Manual, synthetic experiment only. No raw credentials in artifacts or logs.
set -euo pipefail
umask 077
root="$RUNNER_TEMP/agentiplex-distributed"
mkdir -p "$root"
repo="$(cd "$(dirname "$0")/../.." && pwd)"
example="$repo/examples/discussion-team"
attempt="$GITHUB_RUN_ATTEMPT"
roles=(lead expert critic)
kilo_model=nvidia/nemotron-3.5-super-vl:free

download() {
  local name="$1" dir="$2"
  for ((i=0;i<100;i++)); do
    if GH_TOKEN="$GH_TOKEN" timeout 15s gh run download "$GITHUB_RUN_ID" --repo "$GITHUB_REPOSITORY" -n "$name-$attempt" -D "$dir" >/dev/null 2>&1; then return; fi
    sleep 3
  done
  echo "Artifact unavailable: $name" >&2
  return 1
}
install_tunnel() {
  curl -fsSL --retry 2 -o "$root/cloudflared" https://github.com/cloudflare/cloudflared/releases/download/2026.12.0/cloudflared-linux-amd64
  echo "55a73f40dfac9bee4a3bde83d8e8ff9364ba35816c4921adca949dc4fb9ba3ef  $root/cloudflared" | sha256sum --check
  chmod 700 "$root/cloudflared"
}
tunnel() {
  install_tunnel
  env -u GH_TOKEN -u GITHUB_TOKEN "$root/cloudflared" tunnel --no-autoupdate --protocol http2 "$@" > "$root/tunnel.log" 2>&1 &
  echo "$!" > "$root/tunnel.pid"
  for ((i=0;i<60;i++)); do
    grep -Eo 'https://[a-z0-9-]+\.trycloudflare\.com' "$root/tunnel.log" | head -1 > "$root/url" || true
    if [[ -s "$root/url" ]]; then return; fi
    kill -0 "$(cat "$root/tunnel.pid")" || break
    sleep 1
  done
  echo "Quick Tunnel startup failed" >&2
  return 1
}
read_url() {
  local url
  url=$(cat "$1")
  [[ "$url" =~ ^https://[a-z0-9-]+\.trycloudflare\.com$ ]] || return 1
  printf '%s' "$url"
}
auth_config() {
  printf 'header = "Authorization: Bearer %s"\n' "$(cat "$1")" > "$2"
}
wait_http() {
  local stage="$1" pidfile="$2" code rc
  shift 2
  for ((i=0;i<100;i++)); do
    if [[ -n "$pidfile" ]] && ! kill -0 "$(cat "$pidfile")" 2>/dev/null; then
      echo "$stage process exited before readiness" >&2
      if [[ "$stage" == "Local daemon" ]]; then cat "$root/daemon.log" >&2; fi
      return 1
    fi
    rc=0
    code=$(curl -fsS --max-time 5 -o /dev/null -w '%{http_code}' "$@" 2>/dev/null) || rc=$?
    if [[ "$rc" == 0 ]]; then echo "$stage ready"; return; fi
    sleep 2
  done
  echo "$stage readiness failed (curl $rc, HTTP $code)" >&2
  if [[ "$stage" == "Local daemon" ]]; then cat "$root/daemon.log" >&2; fi
  return 1
}
case "$1" in
  provider)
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
  hub-prepare)
    mkdir "$root/offer"
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$root/exchange.key" 2>/dev/null
    openssl pkey -in "$root/exchange.key" -pubout -out "$root/offer/public.pem"
    openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 1 -subj /CN=localhost \
      -addext subjectAltName=DNS:localhost,IP:127.0.0.1 -addext basicConstraints=critical,CA:TRUE \
      -keyout "$root/server.key" -out "$root/server.crt" 2>/dev/null
    tunnel --url https://127.0.0.1:19080 --origin-ca-pool "$root/server.crt" --origin-server-name localhost --http-host-header localhost:19080
    cp "$root/url" "$root/offer/url"
    ;;
  agent-prepare)
    role="$2"
    [[ "$role" == lead || "$role" == expert || "$role" == critic ]]
    download offer "$root/offer"
    read_url "$root/offer/url" >/dev/null
    openssl rand -hex 32 > "$root/mcp.token"
    openssl rand -hex 32 > "$root/gateway.token"
    mkdir "$root/publish"
    cat "$root/mcp.token" "$root/gateway.token" | openssl pkeyutl -encrypt -pubin -inkey "$root/offer/public.pem" \
      -pkeyopt rsa_padding_mode:oaep -pkeyopt rsa_oaep_md:sha256 -out "$root/publish/credentials.enc"
    go build -o "$root/proxy" ./tests/distributedlab
    tunnel --url http://127.0.0.1:8765
    cp "$root/url" "$root/publish/url"
    env -u GH_TOKEN -u GITHUB_TOKEN "$root/proxy" "$(read_url "$root/url")" "$root/gateway.token" > "$root/proxy.log" 2>&1 &
    echo "$!" > "$root/proxy.pid"
    ;;
  hub-run)
    export PATH="$repo/bin:$PATH"
    export AGENTIPLEX_SERVER=https://127.0.0.1:19080
    export AGENTIPLEX_CA_FILE="$root/server.crt"
    export AGENTIPLEX_TOKEN_FILE="$root/operator.token"
    openssl rand -hex 32 > "$AGENTIPLEX_TOKEN_FILE"
    jq -n --arg r "$root" --arg url "$(read_url "$root/url")" '{
      server:{listen:"127.0.0.1:19080",public_url:$url,tls_cert_file:($r+"/server.crt"),tls_key_file:($r+"/server.key")},
      broker:{mode:"embedded",storage:($r+"/data")},
      registry:{namespace:"distributedlab",health_interval:"0s"},
      delivery:{timeout:"20s",retry_delay:"1s",task_poll_interval:"1s",allowed_origins:[],token_files:{}},
      observability:{dashboard:false},protocols:{mcp:{enabled:true}},
      security:{operator_token_file:($r+"/operator.token"),agent_token_files:{}}
    }' > "$root/config.json"
    for role in "${roles[@]}"; do
      download "agent-$role" "$root/$role"
      url=$(read_url "$root/$role/url")
      openssl pkeyutl -decrypt -inkey "$root/exchange.key" -in "$root/$role/credentials.enc" \
        -pkeyopt rsa_padding_mode:oaep -pkeyopt rsa_oaep_md:sha256 -out "$root/$role/credentials"
      mapfile -t pair < "$root/$role/credentials"
      [[ "${#pair[@]}" == 2 && "${pair[0]}" =~ ^[a-f0-9]{64}$ && "${pair[1]}" =~ ^[a-f0-9]{64}$ ]]
      printf '%s\n' "${pair[0]}" > "$root/$role/mcp.token"
      printf '%s\n' "${pair[1]}" > "$root/$role/gateway.token"
      rm "$root/$role/credentials"
      auth_config "$root/$role/gateway.token" "$root/$role/auth.curl"
      jq --arg role "$role" --arg url "$url" --arg r "$root/$role" '
        .delivery.allowed_origins += [$url] | .delivery.token_files[$url]=($r+"/gateway.token") |
        .security.agent_token_files[$role]=($r+"/mcp.token")' "$root/config.json" > "$root/next.json"
      mv "$root/next.json" "$root/config.json"
    done
    # AGENTIPLEX_SERVER is a CLI variable and shadows the daemon server config.
    env -u AGENTIPLEX_SERVER -u GH_TOKEN -u GITHUB_TOKEN agentiplexd --config "$root/config.json" > "$root/daemon.log" 2>&1 &
    echo "$!" > "$root/daemon.pid"
    wait_http "Local daemon" "$root/daemon.pid" --cacert "$AGENTIPLEX_CA_FILE" "$AGENTIPLEX_SERVER/readyz"
    wait_http "Daemon through tunnel" "$root/tunnel.pid" "$(read_url "$root/url")/readyz"
    for role in "${roles[@]}"; do
      url=$(read_url "$root/$role/url")
      wait_http "Remote $role card" "" --config "$root/$role/auth.curl" "$url/.well-known/agent-card.json"
      [[ "$(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' "$url/.well-known/agent-card.json")" == 401 ]]
      agentiplex register "$role" "$url"
    done
    echo "Three authenticated remote A2A agents registered."
    AGENTIPLEX_DISTRIBUTED_DISCUSSION=1 go test -count=1 -v -timeout 15m ./tests/examples -run '^TestDistributedDiscussionActors$'
    ;;
  agent-run)
    role="$2"
    provider="$3"
    [[ "$provider" == opencode || "$provider" == kilo ]]
    hub=$(read_url "$root/offer/url")
    wait_http "Remote daemon" "" "$hub/readyz"
    auth_config "$root/mcp.token" "$root/mcp.curl"
    [[ "$(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' -X POST "$hub/mcp")" == 401 ]]
    curl -fsS --max-time 20 --config "$root/mcp.curl" \
      -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
      -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"distributed-probe","version":"1"}}}' \
      "$hub/mcp" | jq -e '.result.serverInfo.name=="agentiplex"' >/dev/null
    echo "Authenticated cross-runner MCP initialization passed."
    mkdir "$root/workspace" "$root/home"
    cp "$example/roles/$role.md" "$root/role.md"
    policy=reader
    [[ "$role" != lead ]] || policy=coordinator
    cp "$example/policies/$policy.json" "$root/policy.json"
    jq --arg hub "$hub" --arg token "$root/mcp.token" --arg provider "$provider" --arg model "$kilo_model" '
      .mcp.servers.agentiplex.url=($hub+"/mcp") |
      .mcp.servers.agentiplex.oauth=false |
      .mcp.servers.agentiplex.headers={"Authorization":("Bearer {file:"+$token+"}")} |
      if $provider=="kilo" then .model="kilo/nemotron" |
        .providers.kilo={package:"@opencode/ai/providers/openai-compatible",settings:{baseURL:"https://ai-gateway.kilo.ai/api/v1"},models:{nemotron:{modelID:$model}}}
      else . end' "$example/workspace/opencode.json" > "$root/workspace/opencode.json"
    env -i PATH="$PATH" HOME="$root/home" LANG=C.UTF-8 \
      opencode-a2a-lite --name "$role" --port 8001 --workspace "$root/workspace" --system-prompt-file "$root/role.md" --policy-file "$root/policy.json" --no-env > "$root/gateway.log" 2>&1 &
    echo "$!" > "$root/gateway.pid"
    wait_http "Local $role gateway" "$root/gateway.pid" http://127.0.0.1:8001/.well-known/agent-card.json
    echo "$role gateway ready on independent runner."
    # Completion marker is a result, not a work handover. No credentials in it.
    for ((i=0;i<300;i++)); do
      kill -0 "$(cat "$root/gateway.pid")" || { echo "Gateway exited"; exit 1; }
      if GH_TOKEN="$GH_TOKEN" timeout 15s gh run download "$GITHUB_RUN_ID" --repo "$GITHUB_REPOSITORY" -n "finished-$attempt" -D "$root/finished" >/dev/null 2>&1; then
        [[ "$(cat "$root/finished/outcome")" == success ]]
        exit
      fi
      sleep 3
    done
    echo "Experiment did not finish" >&2
    exit 1
    ;;
  cleanup)
    # Only bounded categories, not raw logs/configurations with credentials.
    for file in "$root/gateway.log" "$root/daemon.log" "$root/tunnel.log"; do
      if [[ -f "$file" ]]; then
        grep -Eoi 'provider\.(free-limit|rate-limit|auth|transport)|rate limit|free usage limit|policy was dropped|certificate|connection refused|401 unauthorized|403 forbidden|invalid config|timeout|MCP connection failed|MCP connected|address already in use' "$file" | sort -u || true
      fi
    done
    for name in gateway proxy daemon tunnel; do
      [[ ! -f "$root/$name.pid" ]] || kill "$(cat "$root/$name.pid")" 2>/dev/null || true
    done
    rm -rf "$root"
    ;;
  *) exit 2 ;;
esac
