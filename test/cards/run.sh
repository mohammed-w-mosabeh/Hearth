#!/usr/bin/env bash
# run.sh [APP...]: starts each app of the Launcher's live cards in its own
# container, sets it up as a user would, and reads its card with Hearth's own
# engine (internal/homepage, build tag realapps). Nothing here is Hearth's
# production code; the passwords are made up for one run. Containers remove
# themselves when stopped.
set -euo pipefail
cd "$(dirname "$0")/../.."

# Exact versions with their digests, looked up on 2026-12-23.
declare -A IMAGE=(
  [adguard]=adguard/adguardhome:v0.107.80@sha256:e2e1b48c832f7705be915873f95de0d5114de573736441d7f2923a8a6293027c
  [audiobookshelf]=advplyr/audiobookshelf:3.0.1@sha256:75bb72d40f0bc36791f24c3a1aef95cd4ddab3e1e39ad5eab9ea4fca91a9ef69
  [caddy]=caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
  [freshrss]=freshrss/freshrss:1.31.0-alpine@sha256:2cf8cb46b968cd39f0690938c66c3bf6604404b5125904a35d439c68c006991e
  [gitea]=gitea/gitea:28.5.0@sha256:619803f3608fee9d3689e7747343f09ca341230a0c32122740802609b097fa3d
  [gotify]=gotify/server:3.2.0@sha256:0d136716127ca81f2ffd451b9aaf98c3e9e335e50c0c16d5a49180b5a40468eb
  [grafana]=grafana/grafana:13.4.1@sha256:5733544633c2af3000acf7cb689848aaa9a87f8562d15e3f27b3f0f1341263a7
  [jellyfin]=jellyfin/jellyfin:10.11.11@sha256:aefb67e6a7ff1debdd154a78a7bbb780fd0c873d8639210a7f6a2016ad2b35db
  [navidrome]=deluan/navidrome:0.66.0@sha256:3df0fca81d2b81d3ccff31ab654dff091f87925aaf88ff1724fc4a6baed2e04f
  [ntfy]=binwiederhier/ntfy:v2.39.0@sha256:0d9454429e6ae94723076da75068319e9ad6a9a0d1a4cf73004ba9f21a48e16d
  [pihole]=pihole/pihole:2026.12.0@sha256:dfc42061ef48df869b8ac128ff7a5d4af021d113419ac1458995f100f870d026
  [portainer]=portainer/portainer-ce:2.45.6-alpine@sha256:d6763f4fe52489f0610ef1dd43c445aa78d797f0fb65ca88a84608e1d78992a4
  [prometheus]=prom/prometheus:v3.17.0@sha256:a6f2ddb4d32d78318cb4b13444db5bc15121785be19b74599ae1067a9a20761c
  [prowlarr]=linuxserver/prowlarr:3.2.1@sha256:e89b1e7cabe90c1764742170febaaf01bb8feb2e59c1bbcdb76a3db20fd33c3f
  [qbittorrent]=qbittorrentofficial/qbittorrent-nox:5.3.1-1@sha256:e1f616788e97894585e831da5a104aa09c6d91526fd00d5d931fff047dc3d8bf
  [radarr]=linuxserver/radarr:7.0.3@sha256:07d984c203ea7f124d7382cf8155b3a84737f2d7877447259c9d20b69702d994
  [seerr]=seerr/seerr:v3.5.2@sha256:aadee014b40e28cf9aa4928bc9d1183a6eb08f8c44d543cddc9efdcb16549be2
  [sonarr]=linuxserver/sonarr:4.0.20@sha256:cc6192b35a9e29b784f7ea5f5d0aed048efbecc31289283c502814c51cb56ec7
  [syncthing]=syncthing/syncthing:2.2.0@sha256:49a99e4b6c1304ecd7b726a0fc04c6481a51aa47b5b1cecfb7b595f2ef4f9078
  [traefik]=traefik:v3.8.3@sha256:1b619d8d1a5b81c0669c88bb131d09e8fbf578f5105e6d4bc516121ef7db0a09
  [transmission]=linuxserver/transmission@sha256:4b6f09cc5c6664182f957b8fa2096e80e56f53cc9fde2da6ea2ea10a848fd582
  [uptimekuma]=louislam/uptime-kuma:2.5.13-slim@sha256:4028be66c425621731407e992343d486f7b74e4e28956de032ce85552285beaa
)
declare -A PORT=([adguard]=3000 [audiobookshelf]=80 [caddy]=2019 [freshrss]=80 [gitea]=3000 [gotify]=80 [grafana]=3000 [jellyfin]=8096 [navidrome]=4533 [ntfy]=80 [pihole]=80
  [portainer]=9000 [prometheus]=9090 [prowlarr]=9696 [qbittorrent]=8080 [radarr]=7878 [seerr]=5055 [sonarr]=8989 [syncthing]=8384 [traefik]=8080 [transmission]=9091 [uptimekuma]=3001)

PW='Cards-e2e-Passw0rd!'
HEX=0123456789abcdef0123456789abcdef
W=$(mktemp -d)
cleanup() {
  [ ! -s "$W/ids" ] || xargs docker stop -t 2 <"$W/ids" >/dev/null 2>&1 || true
  rm -rf "$W"
}
trap cleanup EXIT

# up APP [docker options --] [arguments]: starts it and sets URL and ID.
up() {
  local app=$1 opts=()
  shift
  while [ $# -gt 0 ] && [ "$1" != -- ]; do opts+=("$1"); shift; done
  [ $# -eq 0 ] || shift
  [[ " ${opts[*]} " == *" -p "* ]] || opts+=(-p "127.0.0.1::${PORT[$app]}")
  ID=$(docker run -d --rm "${opts[@]}" "${IMAGE[$app]}" "$@")
  echo "$ID" >>"$W/ids" # a file: every app is set up in a subshell
  URL=http://$(docker port "$ID" "${PORT[$app]}/tcp" | head -1)
}
# until_ok PATH [CODES]: waits until the app answers there.
until_ok() {
  local code
  for _ in $(seq 90); do
    code=$(curl -s -o /dev/null -m 5 -w '%{http_code}' "$URL$1" || true)
    [[ " ${2:-200} " == *" $code "* ]] && return 0
    sleep 1
  done
  echo "no answer from $URL$1 (last $code)" >&2
  docker logs "$ID" 2>&1 | tail -5 >&2
  return 1
}
post() { curl -sS -m 30 -H 'Content-Type: application/json' -X POST "${@:3}" -d "$2" "$URL$1"; }
# field NAME: a member of the JSON on standard input.
field() { jq -er "$1"; }

# Each app_* prints {"url", "inputs", "keys"} for the test.
answer() { jq -n --arg url "$URL${3:-}" --argjson inputs "${1:-{\}}" --argjson keys "${2:-{\}}" '{url: $url, inputs: $inputs, keys: $keys}'; }

app_adguard() {
  up adguard
  until_ok /install.html
  post /control/install/configure "{\"web\":{\"ip\":\"0.0.0.0\",\"port\":3000},\"dns\":{\"ip\":\"0.0.0.0\",\"port\":53},\"username\":\"cards\",\"password\":\"$PW\"}" >/dev/null
  until_ok /login.html
  answer '{"user":"cards"}' "{\"password\":\"$PW\"}"
}
app_audiobookshelf() {
  up audiobookshelf --tmpfs /config --tmpfs /metadata --tmpfs /books
  until_ok /status
  post /init "{\"newRoot\":{\"username\":\"cards\",\"password\":\"$PW\"}}" >/dev/null
  local login token user key
  login=$(post /login "{\"username\":\"cards\",\"password\":\"$PW\"}" -H 'x-return-tokens: true')
  token=$(field '.user.accessToken // .user.token' <<<"$login")
  user=$(field .user.id <<<"$login")
  post /api/libraries '{"name":"Books","mediaType":"book","folders":[{"fullPath":"/books"}]}' -H "Authorization: Bearer $token" >/dev/null
  key=$(post /api/api-keys "{\"name\":\"hearth\",\"userId\":\"$user\",\"isActive\":true}" -H "Authorization: Bearer $token" | field .apiKey.apiKey)
  answer '{}' "{\"key\":\"$key\"}"
}
app_caddy() {
  printf '{\n admin :2019\n}\n:8080 {\n reverse_proxy 127.0.0.1:9 127.0.0.1:8\n}\n' >"$W/Caddyfile"
  chmod 644 "$W/Caddyfile"; chmod 755 "$W"
  up caddy -v "$W/Caddyfile:/etc/caddy/Caddyfile:ro"
  until_ok /config/
  answer
}
app_freshrss() {
  up freshrss -e "FRESHRSS_INSTALL=--api-enabled --default-user cards --language en --db-type sqlite" -e "FRESHRSS_USER=--api-password $PW --language en --password $PW --user cards"
  until_ok /api/greader.php
  sleep 3
  answer '{"user":"cards"}' "{\"password\":\"$PW\"}"
}
app_gitea() {
  up gitea -e GITEA__security__INSTALL_LOCK=true
  until_ok /api/healthz
  docker exec -u git "$ID" gitea admin user create --admin --username cards --password "$PW" --email cards@example.org --must-change-password=false >/dev/null
  post /api/v1/user/repos '{"name":"one"}' -u "cards:$PW" >/dev/null
  local key
  key=$(post /api/v1/users/cards/tokens '{"name":"hearth","scopes":["read:repository","read:notification"]}' -u "cards:$PW" | field .sha1)
  answer '{}' "{\"key\":\"$key\"}" /user/login
}
app_gotify() {
  up gotify -e "GOTIFY_DEFAULTUSER_PASS=$PW"
  until_ok /health
  local key app
  key=$(post /client '{"name":"hearth"}' -u "admin:$PW" | field .token)
  app=$(post /application '{"name":"one"}' -u "admin:$PW" | field .token)
  post /message '{"message":"hello","priority":5}' -H "X-Gotify-Key: $app" >/dev/null
  answer '{}' "{\"key\":\"$key\"}"
}
app_grafana() {
  up grafana -e "GF_SECURITY_ADMIN_PASSWORD=$PW"
  until_ok /api/health
  local id key
  id=$(post /api/serviceaccounts '{"name":"hearth","role":"Viewer"}' -u "admin:$PW" | field .id)
  key=$(post "/api/serviceaccounts/$id/tokens" '{"name":"hearth"}' -u "admin:$PW" | field .key)
  answer '{}' "{\"key\":\"$key\"}"
}
app_jellyfin() {
  up jellyfin
  until_ok /Startup/User
  post /Startup/Configuration '{"UICulture":"en-US","MetadataCountryCode":"US","PreferredMetadataLanguage":"en"}' >/dev/null
  curl -sS "$URL/Startup/User" >/dev/null
  post /Startup/User "{\"Name\":\"cards\",\"Password\":\"$PW\"}" >/dev/null
  post /Startup/Complete '' >/dev/null
  local me='MediaBrowser Client="cards", Device="cards", DeviceId="cards", Version="1"' token key
  token=$(post /Users/AuthenticateByName "{\"Username\":\"cards\",\"Pw\":\"$PW\"}" -H "Authorization: $me" | field .AccessToken)
  post '/Auth/Keys?app=hearth' '' -H "Authorization: $me, Token=\"$token\"" >/dev/null
  key=$(curl -sS -H "Authorization: $me, Token=\"$token\"" "$URL/Auth/Keys" | field '.Items[] | select(.AppName == "hearth") | .AccessToken')
  answer '{}' "{\"key\":\"$key\"}" /web/
}
app_navidrome() {
  up navidrome
  until_ok /ping
  post /auth/createAdmin "{\"username\":\"cards\",\"password\":\"$PW\"}" >/dev/null
  answer '{"user":"cards"}' "{\"password\":\"$PW\"}" /app/
}
app_ntfy() {
  up ntfy -- serve
  until_ok /v1/health
  curl -sS -d hello "$URL/cards" >/dev/null
  answer
}
app_pihole() {
  up pihole -e "FTLCONF_webserver_api_password=$PW"
  until_ok /admin/login
  answer '{}' "{\"password\":\"$PW\"}" /admin/login
}
app_portainer() {
  # It looks at the Docker of this test machine, as it does for its user.
  up portainer -v /var/run/docker.sock:/var/run/docker.sock
  until_ok /api/system/status
  local setup
  setup=$(docker logs "$ID" 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -i 'setup.token' | grep -oE '[A-Za-z0-9_-]{20,}' | tail -1)
  post /api/users/admin/init "{\"Username\":\"admin\",\"Password\":\"$PW\"}" -H "X-Setup-Token: $setup" >/dev/null
  local jwt key
  jwt=$(post /api/auth "{\"Username\":\"admin\",\"Password\":\"$PW\"}" | field .jwt)
  curl -sS -H "Authorization: Bearer $jwt" -F Name=local -F EndpointCreationType=1 "$URL/api/endpoints" >/dev/null
  key=$(post /api/users/1/tokens "{\"password\":\"$PW\",\"description\":\"hearth\"}" -H "Authorization: Bearer $jwt" | field .rawAPIKey)
  answer '{}' "{\"key\":\"$key\"}"
}
app_prometheus() {
  up prometheus
  until_ok /-/ready
  sleep 5
  answer
}
arr() { # APP NAME PATH
  up "$1" -e "${2}__AUTH__APIKEY=$HEX" --tmpfs /config
  until_ok "$3?apikey=$HEX"
  answer '{}' "{\"key\":\"$HEX\"}"
}
app_prowlarr() { arr prowlarr PROWLARR /api/v1/system/status; }
app_radarr() { arr radarr RADARR /api/v3/system/status; }
app_sonarr() { arr sonarr SONARR /api/v3/system/status; }
app_qbittorrent() {
  # It refuses a Host header with another port than its own.
  PORT[qbittorrent]=18080
  up qbittorrent -p 127.0.0.1:18080:18080 -e QBT_LEGAL_NOTICE=confirm -e QBT_WEBUI_PORT=18080 --tmpfs /config --tmpfs /downloads
  until_ok /
  local pw
  pw=$(docker logs "$ID" 2>&1 | sed -n 's/.*temporary password is provided for this session: //p' | tr -d '\r ' | head -1)
  answer '{"user":"admin"}' "{\"password\":\"$pw\"}"
}
app_seerr() {
  up seerr -e "API_KEY=$HEX"
  until_ok /api/v1/status
  # Its key acts as its first user, who comes from a media server; here the
  # row is written by hand.
  docker exec -w /app "$ID" node -e '
    const D = require("sqlite3"); const d = new D.Database("/app/config/db/db.sqlite3");
    d.run("INSERT INTO user (id, email, permissions, userType, avatar) VALUES (1, ?, 2, 2, ?)", ["cards@example.org", ""], (e) => { if (e) { console.error(e.message); process.exit(1); } });' >&2
  answer '{}' "{\"key\":\"$HEX\"}"
}
app_syncthing() {
  up syncthing -e "STGUIAPIKEY=$HEX" -e STGUIADDRESS=0.0.0.0:8384
  until_ok /rest/noauth/health
  post /rest/config/folders '{"id":"one","label":"One","path":"/var/syncthing/one"}' -H "X-API-Key: $HEX" >/dev/null
  curl -sS -o /dev/null -m 5 "$URL/rest/noauth/health"
  sleep 4
  answer '{}' "{\"key\":\"$HEX\"}"
}
app_traefik() {
  up traefik -- --api.insecure=true --providers.file.filename=/none --entrypoints.web.address=:80
  until_ok /api/overview
  answer '{}' '{}' /dashboard/
}
app_transmission() {
  up transmission -e USER=cards -e "PASS=$PW" --tmpfs /config
  until_ok /transmission/web/ '200 401'
  answer '{"user":"cards"}' "{\"password\":\"$PW\"}" /transmission/web/
}
app_uptimekuma() {
  up uptimekuma -e UPTIME_KUMA_DB_TYPE=sqlite --tmpfs /app/data
  until_ok /api/entry-page
  sleep 3
  # Its settings are made over socket.io; here by its long polling.
  local sid io="$URL/socket.io/?EIO=4&transport=polling"
  sid=$(curl -sS "$io" | sed 's/^0//' | field .sid)
  io+="&sid=$sid"
  # send TEXT: one packet; listen PATTERN: reads until it comes.
  send() { curl -sS -H 'Content-Type: text/plain;charset=UTF-8' --data-binary "$1" "$io" >/dev/null; }
  listen() {
    local got
    for _ in $(seq 30); do
      got=$(curl -sS -m 30 "$io")
      [ "$got" != 2 ] || send 3
      if [[ "$got" == *"$1"* ]]; then printf '%s' "$got" | tr '\036' '\n' | grep -F -- "$1" | head -1; return 0; fi
    done
    return 1
  }
  send 40
  listen '40{' >/dev/null
  send "420[\"setup\",\"cards\",\"$PW\"]"
  listen '430[' >&2
  send "421[\"login\",{\"username\":\"cards\",\"password\":\"$PW\",\"token\":\"\"}]"
  listen '431[' >/dev/null
  local id
  send '422["add",{"type":"http","name":"self","url":"http://127.0.0.1:3001","method":"GET","interval":20,"retryInterval":20,"resendInterval":0,"maxretries":0,"timeout":16,"notificationIDList":{},"ignoreTls":false,"upsideDown":false,"packetSize":56,"expiryNotification":false,"maxredirects":10,"accepted_statuscodes":["200-299"],"dns_resolve_type":"A","dns_resolve_server":"1.1.1.1","conditions":[],"active":true,"rabbitmqNodes":[],"kafkaProducerBrokers":[],"kafkaProducerSaslOptions":{"mechanism":"None"}}]'
  id=$(listen '432[' | tee /dev/stderr | sed 's/^432//' | field '.[0].monitorID')
  send '423["addStatusPage","Home","home"]'
  listen '433[' >/dev/null
  send "424[\"saveStatusPage\",\"home\",{\"id\":1,\"slug\":\"home\",\"title\":\"Home\",\"description\":null,\"icon\":\"/icon.svg\",\"theme\":\"auto\",\"autoRefreshInterval\":300,\"published\":true,\"showTags\":false,\"domainNameList\":[],\"customCSS\":\"\",\"footerText\":null,\"showPoweredBy\":true,\"analyticsId\":null,\"analyticsScriptUrl\":null,\"analyticsType\":null,\"showCertificateExpiry\":false,\"showOnlyLastHeartbeat\":false},\"/icon.svg\",[{\"name\":\"All\",\"monitorList\":[{\"id\":$id}]}]]"
  listen '434[' >&2
  sleep 5
  answer '{"slug":"home"}' '{}' /dashboard
}

apps=("$@")
[ ${#apps[@]} -gt 0 ] || mapfile -t apps < <(printf '%s\n' "${!IMAGE[@]}" | sort)
bad=0
for app in "${apps[@]}"; do
  if (cat >"$W/$app.json.tmp" < <("app_$app"; echo "{\"ok\":true}")) 2>"$W/$app.err" && jq -se 'length == 2 and (.[0].url | length > 0)' "$W/$app.json.tmp" >/dev/null 2>&1; then
    jq -s --arg app "$app" '.[0] + {app: $app}' "$W/$app.json.tmp" >"$W/$app.json"
    HEARTH_CARD="$W/$app.json" CGO_ENABLED=0 go test -tags realapps -count=1 -run '^TestRealApp$' -v ./internal/homepage 2>&1 | grep -E 'real |--- FAIL|_test.go' || bad=1
  else
    echo "$app: could not be set up"
    tail -5 "$W/$app.err"
    bad=1
  fi
  [ ! -s "$W/ids" ] || xargs docker stop -t 2 <"$W/ids" >/dev/null 2>&1 || true
  rm -f "$W/ids"
done
exit $bad
