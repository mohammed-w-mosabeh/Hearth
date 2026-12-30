# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# A secret of its own in every place Hearth reads (docs/specs/plus.md, R15).
# Then everything that can read does, and every store, log, export, report and
# answer is searched. A leak names its place by the secret's number.
echo "== secret scan (R15)"
usermod -aG hearth,systemd-journal "$user"
systemctl restart "user@$uid.service"
wait_until 30 curl -fsS "http://127.0.0.1:$port/" || fail "hearthd back"
key=$(api_key)
sput() { curl -s -X PUT -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:$port/api/v1/$1"; }
scan=/tmp/hearth-scan; mkdir -m 700 $scan $scan/api $scan/export $scan/mcp $scan/cli
v() { echo "Zq${1}xW7vK2mPp9Lr4Ts8"; } # the secret number N
home=/home/$user; data=$home/.local/share/hearth; conf=$home/.config/hearth

# 1 a file in /etc; 2 a failed service's log; 3 a package source; 4 a Flatpak
# override; 5 a service's address; 6 a live card's key; 7 an alert channel;
# 8 a program's arguments; 9 a server for backups; 10 a unit's environment;
# 11 a container's label is in the live Docker tests; 12 a journal line.
printf 'user=x\napi_key=%s\n' "$(v 1)" >/etc/itest-scan.conf; chmod 644 /etc/itest-scan.conf
systemctl start hearth-config-snapshot.service; sleep 1
printf 'user=y\napi_key=%s\n' "$(v 1)" >/etc/itest-scan.conf
systemctl start hearth-config-snapshot.service
cat >/etc/systemd/system/itest-scan.service <<U
[Service]
Environment=DB_PASSWORD=$(v 10)
ExecStart=/bin/sh -c 'echo "login failed password=$(v 2)"; echo "Authorization: Bearer $(v 2)"; exit 1'
U
systemctl daemon-reload; systemctl start itest-scan.service || true
printf 'deb [trusted=yes] https://itest:%s@127.0.0.1:1/debian ./\n' "$(v 3)" >/etc/apt/sources.list.d/itest-scan.list
asuser mkdir -p "$home/.local/share/flatpak/overrides"
printf '[Environment]\nAPI_TOKEN=%s\n' "$(v 4)" | asuser tee "$home/.local/share/flatpak/overrides/org.itest.Scan" >/dev/null
card='{"app":"custom","path":"/n","headers":["X-Api-Key"],"fields":[{"label":"N","path":"n"}]}'
post launcher/services "{\"name\":\"Scan\",\"url\":\"http://127.0.0.1:8765/?token=$(v 5)\",\"health_check\":true}" >/dev/null
sid=$(pkgs_api launcher | jq '.services[] | select(.name == "Scan") | .id')
check "a service to look at" test -n "$sid"
post launcher/services "{\"name\":\"Keyed\",\"url\":\"http://127.0.0.1:8766/\",\"health_check\":true,\"card\":$card}"
kid=$(pkgs_api launcher | jq '.services[] | select(.name == "Keyed") | .id')
sput "launcher/services/$kid/keys" "{\"values\":{\"X-Api-Key\":\"$(v 6)\"}}"
check "its key is stored" grep -q "$(v 6)" "$home/.config/hearth/launcher-keys.json"
sput alerts/channels "{\"ntfy\":{\"server\":\"https://ntfy.example\",\"topic\":\"scan\",\"token\":\"$(v 7)\"}}" >/dev/null
systemd-run --quiet --unit=itest-scan-args --uid="$user" python3 -c 'import time; time.sleep(900)' "--password=$(v 8)"
post backups "$(jq -nc --arg s "$(v 9)" --arg h "$home" '{plan:{id:"",name:"scan",folders:[$h],skip:[],target:{kind:"rest",url:"http://127.0.0.1:9/x/"},when:"hand",hour:12,metered:true,leave_out:true,keep:{daily:7,weekly:4,monthly:12},weeks:8,same:true},keys:{id:"u",secret:$s},password:""}')" >/dev/null
logger -t itest-scan "itestscan password=$(v 12) and token: $(v 12)"
sleep 2

# Everything reads.
post updates/look '{}' >/dev/null || true; post config/refresh '{}' >/dev/null || true; sleep 5
for r in alerts/channels alerts/events alerts/metrics alerts/rules app-health apps apps/running areas/restore areas/backups areas/config areas/updates areas/permissions areas/shares areas/tailscale areas/launcher areas/ai \
	automations automations/export backup backups backups/attention backups/disks backups/remotes boot broker/status changes changes/snapshots config/status config/timeline config/mine config/merges connectivity containers crashes \
	disks/health disks/usage docker docker/usage firewall flatpak/attention flatpak/rights forecasts games hardware health helpers/audit helpers/status hissa/status info insight/energy jobs launcher launcher/cards launcher/import launcher/suggestions \
	markers mcp mcp/calls metrics/history metrics/live modes net/lineage net/sockets net/state pkgs pkgs/updates power processes profiles proxy recovery reports/items reports/machine reports/weekly restart restore restore/attention restore/full \
	samba security security/access security/integrity services session stack-grants stacks system/autostart system/info system/network tailnet tailnet/attention terminal tokens tools uninstall/ops updates; do
	pkgs_api "$r" >"$scan/api/${r//\//_}"
done
for p in week day; do for f in html md; do pkgs_api "reports/machine?period=$p&format=$f" >"$scan/export/report-$p.$f"; done; done
row=$(pkgs_api config/timeline | jq -c '[.points[] | .id as $s | .changes[] | select(.path == "itest-scan.conf") | {s:$s,e:.id}][0]')
check "the change of the file is in the history" test "$row" != null
pkgs_api "config/change?snapshot=$(jq -r .s <<<"$row")&entry=$(jq -r .e <<<"$row")" >$scan/api/config_change
pkgs_api "config/versions?entry=$(jq -r .e <<<"$row")" >$scan/api/config_versions
check "which says that the text is withheld" grep -q '"why":"secret"' $scan/api/config_change
pkgs_api backup/export >$scan/export/settings.json
post actions/hearth/backup '{"target":"database"}' >/dev/null
sput mcp '{"on":true,"paused":false}' >/dev/null
post mcp/clients "{\"id\":\"scan\",\"name\":\"scan\",\"kind\":\"cursor\",\"groups\":$(pkgs_api mcp | jq -c .groups),\"local\":false,\"real\":false,\"days\":7}" >/dev/null
S_INIT='{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"itest","version":"1"}}}'
sbridge() { printf '%s\n' "$S_INIT" '{"jsonrpc":"2.0","method":"notifications/initialized"}' "$1" | asuser env HOME="$home" timeout 120 /usr/bin/hearth mcp --client scan 2>&1 || true; }
sbridge '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' >$scan/mcp/list
names=$(grep '"id":1[,}]' $scan/mcp/list | jq -r '.result.tools[] | select((.inputSchema.required // []) | length == 0) | .name')
check "the tools are there" test "$(wc -w <<<"$names")" -gt 20
for n in $names; do sbridge "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"$n\",\"arguments\":{}}}" >"$scan/mcp/$n"; sleep 1.2; done
for a in '{"search":"itestscan","since_minutes":60}' '{"unit":"itest-scan.service"}'; do
	sbridge "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"journal\",\"arguments\":$a}}" >>$scan/mcp/journal-asked; sleep 1.2
done
check "an AI client was told of the planted lines" grep -q itestscan $scan/mcp/journal-asked
curl -s -X DELETE -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" "http://127.0.0.1:$port/api/v1/mcp/clients/scan" >/dev/null
post tokens '{"name":"scan"}' >/dev/null
for c in status ports alerts restore backups config updates permissions shares tailscale launcher ai; do
	asuser env HOME="$home" hearth --token-file "$conf/tokens/scan.token" "$c" >"$scan/cli/$c.txt" 2>&1 || true
	asuser env HOME="$home" hearth --token-file "$conf/tokens/scan.token" --json "$c" >"$scan/cli/$c.json" 2>&1 || true
done
check "the commands answer" grep -q '"services"' $scan/cli/launcher.json
journalctl --no-pager -o verbose --boot _SYSTEMD_UNIT=hearth-broker.service + _SYSTEMD_USER_UNIT=hearthd.service + _COMM=hearthd + _COMM=hearth-broker + _COMM=hearth + _COMM=hearth-fixd >$scan/journal || true

# found N PLACE...: files among PLACE that hold the secret number N
found() { local n=$1; shift; grep -ralF -- "$(v "$n")" "$@" 2>/dev/null | sort -u || true; }
none() { # none TEXT N PLACE...
	local t=$1 f; shift; f=$(found "$@")
	if [ -z "$f" ]; then pass "$t"; else fail "$t: ${f//$'\n'/, }"; fi
}
own=("$scan/journal" /var/log/hearth /var/lib/hearth "$data")
none "1 a key in /etc: in no store, answer, report or log" 1 "${own[@]}" $scan
none "2 a failed service's password: in no store, answer or report" 2 "${own[@]}" $scan
none "3 a source's password" 3 "${own[@]}" $scan
none "4 an app's variable" 4 "${own[@]}" $scan
none "5 a token in an address: not for AI clients, commands, reports, logs" 5 $scan/mcp $scan/cli $scan/export/report-* $scan/journal /var/log/hearth /var/lib/hearth
none "6 a live card's key: only in its own file" 6 "${own[@]}" $scan
check "6 which nobody else reads" test "$(found 6 "$conf")" = "$conf/launcher-keys.json" -a "$(stat -c %a "$conf/launcher-keys.json")" = 600
none "7 an alert channel's token: only in its own file" 7 "${own[@]}" $scan
check "7 which nobody else reads" test "$(found 7 "$conf")" = "$conf/channels.json" -a "$(stat -c %a "$conf/channels.json")" = 600
none "8 a program's argument: not for AI clients, commands, reports, logs" 8 $scan/mcp $scan/cli $scan/export "${own[@]}"
none "9 a backup server's password: only in its own file" 9 "${own[@]}" $scan
check "9 which nobody else reads" test "$(found 9 "$conf")" = "$conf/backup-keys.json" -a "$(stat -c %a "$conf/backup-keys.json")" = 600
none "10 a unit's variable" 10 "${own[@]}" $scan
none "12 a line in the journal: masked for AI clients, in nothing Hearth keeps" 12 $scan/mcp $scan/cli $scan/export "${own[@]}"
# The keys that open Hearth itself.
for k in "$key" "$(cat "$conf/token")" "$(cat "$conf/tokens/scan.token")"; do
	f=$(grep -ralF -- "$k" "${own[@]}" $scan 2>/dev/null || true)
	if [ -z "$f" ]; then pass "a key of Hearth's is nowhere else"; else fail "a key of Hearth's is in ${f//$'\n'/, }"; fi
done
# What this section left.
systemctl stop itest-scan-args.service
curl -s -X DELETE -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" "http://127.0.0.1:$port/api/v1/launcher/services/$sid" >/dev/null
curl -s -X DELETE -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" "http://127.0.0.1:$port/api/v1/launcher/services/$kid" >/dev/null
sput mcp '{"on":false,"paused":false}' >/dev/null
rm -rf /etc/itest-scan.conf /etc/systemd/system/itest-scan.service /etc/apt/sources.list.d/itest-scan.list "$home/.local/share/flatpak/overrides/org.itest.Scan" /tmp/hearth-scan
systemctl daemon-reload
