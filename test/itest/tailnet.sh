# shellcheck shell=bash
# Read by check.sh, whose helpers it uses (and samba.sh's fsays).
# Tailscale (docs/specs/plus.md C6, R12) on a live connection: the real
# tailscaled, two more devices, and a control server of our own (Headscale) on
# this container's loopback. No account and no server on the internet. The
# programs come from test/itest/tailnet, run.sh puts them in /root/tailnet.
echo "== Tailscale (R12)"
fsays() { # fsays "description" jq-filter json
	if jq -e "$2" >/dev/null 2>&1 <<<"$3"; then pass "$1"; else fail "$1: ${3:0:1500}"; fi
}
tn() { pkgs_api "tailnet${1:-}"; }
tn_is() { tn "${2:-}" | jq -e "$1" >/dev/null 2>&1; }
key=$(api_key)
fsays "without Tailscale the page says so" '.installed == false and .devices == []' "$(tn)"

install -m 755 /root/tailnet/tailscale /usr/bin/tailscale
fsays "installed, but its service does not run" '.installed and .state == "no_daemon"' "$(tn)"
mkdir -p /srv/headscale; H=/srv/headscale
cat >$H/config.yaml <<'CONF'
server_url: http://127.0.0.1:18080
listen_addr: 127.0.0.1:18080
metrics_listen_addr: 127.0.0.1:19090
grpc_listen_addr: 127.0.0.1:15443
noise: { private_key_path: /srv/headscale/noise.key }
prefixes: { v4: 100.64.0.0/10, v6: "fd7a:115c:a1e0::/48", allocation: sequential }
derp:
  server: { enabled: false }
  urls: []
  paths: [/srv/headscale/derp.yaml]
  auto_update_enabled: false
disable_check_updates: true
node: { expiry: 72h }
database: { type: sqlite, sqlite: { path: /srv/headscale/db.sqlite } }
dns: { magic_dns: true, base_domain: itest.example, override_local_dns: false, nameservers: { global: [] } }
unix_socket: /srv/headscale/headscale.sock
unix_socket_permission: "0700"
logtail: { enabled: false }
CONF
cat >$H/derp.yaml <<'CONF'
regions:
  900:
    regionid: 900
    regioncode: here
    regionname: Here
    nodes: [{ name: 900a, regionid: 900, hostname: relay.invalid, ipv4: 127.0.0.1, derpport: 18443, stunport: -1 }]
CONF
hs() { /root/tailnet/headscale -c $H/config.yaml "$@"; }
daemon() { # daemon NAME PORT -- a tailscaled without a network card of its own
	local sock=/run/tailscale-$1.sock dir=/srv/ts-$1
	[ "$1" != here ] || { mkdir -p /run/tailscale; sock=/run/tailscale/tailscaled.sock; }
	mkdir -p "$dir"
	systemd-run --quiet --unit "itest-ts-$1" -E TS_NO_LOGS_NO_SUPPORT=true /root/tailnet/tailscaled --tun=userspace-networking --port "$2" --statedir "$dir" --socket "$sock"
	wait_until 20 test -S "$sock"
}
ts() { # ts NAME ARGS...
	local sock=/run/tailscale-$1.sock; [ "$1" != here ] || sock=/run/tailscale/tailscaled.sock
	shift; timeout 60 /usr/bin/tailscale --socket "$sock" "$@"
}
systemd-run --quiet --unit itest-headscale /root/tailnet/headscale -c $H/config.yaml serve
check "the control server answers" wait_until 30 curl -fsS http://127.0.0.1:18080/health
daemon here 41641; daemon laptop 41642; daemon other 41643
fsays "not signed in is told" '.installed and .state == "login" and .tested' "$(tn)"
hs users create me >/dev/null; hs users create somebody >/dev/null
join() { # join NAME USERID ARGS...
	local n=$1 k; k=$(hs preauthkeys create --user "$2" --expiration 1h -o json | jq -r .key); shift 2
	ts "$n" up --login-server http://127.0.0.1:18080 --auth-key "$k" --hostname "itest-$n" "$@"
}
check "this computer joins" join here 1
check "a device of mine joins, with a network behind it" join laptop 1 --advertise-routes 10.20.0.0/16 --advertise-exit-node
check "a device of somebody else joins" join other 2
check "the page is connected" wait_until 20 tn_is '.state == "running" and (.devices | length) == 2'
v=$(tn)
fsays "its own name and address" '.me.name == "itest-here" and (.me.ips | index("100.64.0.1")) and .suffix == "itest.example"' "$v"
fsays "my device by its name, online" '[.devices[] | select(.mine)] | length == 1 and .[0].name == "itest-laptop" and .[0].online' "$v"
fsays "somebody else's without it" '[.devices[] | select(.mine | not)] | length == 1 and .[0].nameless and .[0].name == ""' "$v"
check "nor anywhere else in the answer" not grep -q 'itest-other\|somebody' <<<"$v"
fsays "with it when I ask" '[.devices[] | select(.mine | not)][0].name == "itest-other"' "$(tn '?names=1')"

check "a packet reaches the laptop" ts here ping --until-direct=false -c 5 itest-laptop
check "and the page says it goes directly" wait_until 20 tn_is '[.devices[] | select(.mine)][0].path == "direct"'
hs nodes approve-routes --identifier 2 --routes 10.20.0.0/16,0.0.0.0/0,::/0 >/dev/null
check "the network behind it is shown, and that it can be the way out" wait_until 20 tn_is '[.devices[] | select(.mine)][0] | .routes == ["10.20.0.0/16"] and .exit_can'
ts here set --exit-node itest-laptop --exit-node-allow-lan-access
check "the way out in use is shown" wait_until 20 tn_is '[.devices[] | select(.mine)][0].exit'
ts here set --exit-node=

fsays "the sign-in ends within a week: on Home" '[.items[] | select(.kind == "expires")] | length == 1' "$(tn /attention)"
fsays "nothing is published" '.served == [] and (.serve_unknown | not)' "$(tn)"
ts here serve --bg --http 8088 http://127.0.0.1:"$port" >/dev/null
fsays "what serve publishes is shown, for the network only" '.served | length == 1 and .[0].port == 8088 and .[0].kind == "web" and (.[0].public | not)' "$(tn)"
ts here serve reset
# Funnel needs Tailscale's own servers. The daemon keeps the setting all the
# same, which is what Hearth reads.
curl -fsS --unix-socket /run/tailscale/tailscaled.sock -X POST -d '{"TCP":{"443":{"HTTPS":true}},"Web":{"itest-here.itest.example:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:3000"}}}},"AllowFunnel":{"itest-here.itest.example:443":true}}' http://local-tailscaled.sock/localapi/v0/serve-config
fsays "Funnel is public" '.served | length == 1 and .[0].public and .[0].to == "http://127.0.0.1:3000"' "$(tn)"
fsays "and critical in Security" '[.checks[] | select(.id == "published")][0].findings | any(.code == "published.funnel" and .severity == "critical")' "$(pkgs_api security)"
ts here serve reset
fsays "netcheck answers" 'has("udp")' "$(post tailnet/netcheck '{}')"

echo "-- a device's address in the Launcher"
at=$(tn | jq -r '[.devices[] | select(.mine)][0].ips[0]')
fsays "it is added to a host" '.id > 0' "$(post launcher/hosts "$(jq -nc --arg a "$at" '{name:"Laptop",addresses:[$a]}')")"
fsays "and kept" 'any(.hosts[]; .name == "Laptop" and (.addresses | index("'"$at"'")))' "$(pkgs_api launcher)"

ts laptop down
check "a device that left is offline" wait_until 60 tn_is '[.devices[] | select(.mine)][0] | (.online | not) and .seen > 0'
ts here down
check "disconnected is told" wait_until 20 tn_is '.state == "stopped"'
ts here up --login-server http://127.0.0.1:18080 --hostname itest-here --reset
check "and connected again" wait_until 20 tn_is '.state == "running"'
hs nodes expire --identifier 1 >/dev/null
check "an ended sign-in is told" wait_until 30 tn_is '.state == "login" or .me.expired'
systemctl stop itest-ts-here
check "a service that stopped is told" wait_until 20 tn_is '.state == "no_daemon"'
systemctl stop itest-ts-laptop itest-ts-other itest-headscale
unlink /usr/bin/tailscale
