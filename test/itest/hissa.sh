# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# A mode with a Hissa profile (docs/specs/hissa-tabib.md, Phase 10) with
# Debian's NetworkManager and hearth-netd in its own sandbox: one switch blocks
# the network, holds the updates and stops a service; reverting puts all back.
# "Phone" is a veth to a network namespace with a web server behind it.
echo "== a travel mode (Hissa phase 10)"
hsays() { # hsays "description" jq-filter path: the answer, polled for up to 40 s
	local got
	for _ in $(seq 80); do
		got=$(pkgs_api "$3")
		if jq -e "$2" >/dev/null 2>&1 <<<"$got"; then pass "$1"; return; fi
		sleep 0.5
	done
	fail "$1: ${got:0:800}"
}
hput() { curl -s -X PUT -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:$port/api/v1/hissa/$1"; }
fetch() { systemd-run --quiet --wait --collect --unit="itest-fetch-$1" curl -s --max-time 6 -o /dev/null http://192.0.2.1/; }
timers() { systemctl is-active apt-daily.timer apt-daily-upgrade.timer | sort -u; }
timers_are() { [ "$(timers)" = "$1" ]; }
heavy_is() { [ "$(asuser systemctl --user is-active itest-heavy.service)" = "$1" ]; }

mkdir -p /etc/NetworkManager/conf.d
printf '[main]\nno-auto-default=*\n[keyfile]\nunmanaged-devices=*,except:interface-name:phone0\n' >/etc/NetworkManager/conf.d/itest.conf
rm -f /etc/NetworkManager/conf.d/10-globally-managed-devices.conf
apt-get install -y -qq --no-install-recommends /opt/nm-debs/*.deb >/tmp/nm-apt.log 2>&1 || { fail "the real NetworkManager is installed"; tail -5 /tmp/nm-apt.log; }
systemctl restart NetworkManager || true
ip netns add phone
ip link add phone0 type veth peer name peer netns phone
ip -n phone addr add 172.20.10.1/28 dev peer
ip -n phone addr add 192.0.2.1/32 dev lo
ip -n phone link set lo up
ip -n phone link set peer up
systemd-run --quiet --unit=itest-phone ip netns exec phone python3 -m http.server -d /opt/nm-debs -b 192.0.2.1 80
nmcli con add type ethernet con-name Phone ifname phone0 autoconnect no ipv4.method manual ipv4.addresses 172.20.10.2/28 \
	ipv4.gateway 172.20.10.1 ipv4.routes '192.0.2.1/32 172.20.10.1' ipv6.method disabled connection.metered yes >/dev/null
systemctl start apt-daily.timer apt-daily-upgrade.timer
mkdir -p /home/$user/.config/systemd/user
printf '[Service]\nExecStart=/usr/bin/sleep infinity\n' >/home/$user/.config/systemd/user/itest-heavy.service
chown -R $user:$user /home/$user/.config/systemd
asuser systemctl --user daemon-reload
asuser systemctl --user start itest-heavy.service
systemctl restart hearth-netd
key=$(api_key)

nmcli -w 20 con up Phone >/dev/null || fail "the phone's network is up"
hsays "netd sees the metered network" '.available and .network.name == "Phone" and .state == "metering"' hissa/status
check "without a profile the network works" fetch before
check "and updates run" timers_are active
strict=$(pkgs_api hissa/profiles | jq -r '.profiles[] | select(.default_action == "block").name')
home=$(pkgs_api hissa/profiles | jq '.profiles[] | select(.name == "Home").id')
phone=$(pkgs_api hissa/networks | jq '.networks[] | select(.name == "Phone").id')
check "the network has a profile of its own" jq -e .applied <<<"$(hput "networks/$phone" "{\"profile_id\":$home}")"

mode=$(post profiles "$(jq -nc --arg p "$strict" '{"name":"Travel","auto_game":false,"items":[{"kind":"setting","target":"hissa-profile","do":$p},{"kind":"unit","target":"user/itest-heavy.service","do":"stop"}]}')" | jq .id)
check "the mode's file names the profile" grep -rq "^ *hissa_profile = \"$strict\"" /home/$user/.config/hearth/modes
tok=$(post actions/profile/activate "{\"target\":\"$mode\",\"preview\":true}")
check "the preview has both items" test "$(jq '.items | length' <<<"$tok")" = 2
done=$(post actions/profile/activate "{\"target\":\"$mode\",\"token\":$(jq .token <<<"$tok")}")
if jq -e '.done == 2 and .failed == []' >/dev/null 2>&1 <<<"$done"; then pass "one switch does both"; else fail "one switch does both: $done"; fi
hsays "netd applies the strict profile" ".profile == \"$strict\" and .mode_profile == \"$strict\"" hissa/status
check "the network is blocked" not fetch during
check "updates are held" wait_until 20 timers_are inactive
check "the service is stopped" heavy_is inactive
hsays "the network's own profile is untouched" ".networks[] | select(.name == \"Phone\").profile_id == $home" hissa/networks

asuser systemctl --user restart hearthd.service
wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back"
key=$(api_key)
hsays "the mode outlives a restart of hearthd" ".available and .profile == \"$strict\"" hissa/status

done=$(post actions/profile/deactivate "{\"target\":\"$mode\"}")
if jq -e '.failed == []' >/dev/null 2>&1 <<<"$done"; then pass "reverted"; else fail "reverted: $done"; fi
hsays "netd has the network's own profile again" '.profile == "Home" and (.mode_profile // "") == ""' hissa/status
check "the network works again" fetch after
check "updates run again" wait_until 30 timers_are active
check "the service runs again" heavy_is active

# Count and control on a network that is not metered (policy "watch").
strictid=$(pkgs_api hissa/profiles | jq --arg n "$strict" '.profiles[] | select(.name == $n).id')
check "the network is counted without being metered" jq -e .nm_updated <<<"$(hput "networks/$phone" '{"metered_policy":"watch"}')"
hsays "netd counts on it" '.state == "metering" and .network.active and (.network.metered | not)' hissa/status
check "NetworkManager is not told that it is metered" test "$(nmcli -g connection.metered con show Phone)" = unknown
check "the network works while it is counted" fetch watched
hsays "its apps are listed with their use" '[.apps[] | select(.today.in > 0)] | length > 0' hissa/apps
check "a strict profile is sent" jq -e .applied <<<"$(hput "networks/$phone" "{\"profile_id\":$strictid}")"
check "it blocks here too" not fetch watchblocked
check "but holds no updates" timers_are active
check "its own profile again" jq -e .applied <<<"$(hput "networks/$phone" "{\"profile_id\":$home}")"
check "and the network works" fetch watchafter

# What this section left.
nmcli -w 20 con down Phone >/dev/null || true
nmcli con delete Phone >/dev/null || true
systemctl stop itest-phone.service NetworkManager.service apt-daily.timer apt-daily-upgrade.timer
ip link del phone0 2>/dev/null || true
ip netns del phone
asuser systemctl --user stop itest-heavy.service
rm -f /home/$user/.config/systemd/user/itest-heavy.service /etc/NetworkManager/conf.d/itest.conf
asuser systemctl --user daemon-reload
