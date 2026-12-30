# Hissa end to end (Phases 2, 5 and 8): hearth-netd in its real sandbox with
# the real NetworkManager, systemd and snapd, and hearthd as the user. Needs
# deferral-lib.py beside it. "Phone" is metered, "Home" is not; each is a
# veth into its own network namespace with a web server behind it.
. ./lib.sh
until_ok() { local n=$1; shift; for _ in $(seq "$n"); do "$@" >/dev/null 2>&1 && return 0; sleep 1; done; return 1; }
wait_is() { # NAME WANT CMD...: polled for up to 90 s
	local name=$1 want=$2 got; shift 2
	for _ in $(seq 90); do got=$("$@" 2>&1); [[ $got == $want ]] && break; sleep 1; done
	is "$name" "$got" "$want"
}
uid=$(id -u owner)
asuser() { runuser -u owner -- env XDG_RUNTIME_DIR=/run/user/$uid DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$uid/bus "$@"; }

echo "--- setup"
: >/etc/NetworkManager/conf.d/10-globally-managed-devices.conf
systemctl restart NetworkManager; nmcli -t general >/dev/null
for c in $(nmcli -g UUID con show); do nmcli -w 5 con delete "$c" >/dev/null; done
for i in $(nmcli -g DEVICE dev); do [ "$i" = lo ] || nmcli dev set "$i" managed no; done
head -c 5000000 /dev/zero >/srv/blob
net() { # NAME DEVICE SUBNET METERED
	ip netns add "$2"; ip link add "$2" type veth peer name peer netns "$2"
	ip -n "$2" addr add "$3.2/24" dev peer; ip -n "$2" link set peer up; ip -n "$2" link set lo up
	ip -n "$2" addr add 192.0.2.1/32 dev lo; ip -n "$2" route add default via "$3.1"
	ip netns exec "$2" python3 -m http.server -d /srv -b 192.0.2.1 80 >/dev/null 2>&1 &
	nmcli con add type ethernet con-name "$1" ifname "$2" autoconnect no ipv4.method manual ipv4.addresses "$3.1/24" ipv4.gateway "$3.2" ipv6.method disabled connection.metered "$4" >/dev/null
}
net Home home0 10.77.1 no; net Phone phone0 10.77.2 yes
systemd-run -q --unit=docker "$(command -v python3)" "$PWD/deferral-lib.py" docker http://192.0.2.1/blob
systemctl start apt-daily.timer apt-daily-upgrade.timer
systemctl unmask snapd.service snapd.socket 2>/dev/null; systemctl start snapd.socket
snapd() { curl -s --max-time 60 --unix-socket /run/snapd.socket "$@"; }
snap_metered() { snapd 'http://x/v2/snaps/system/conf?keys=refresh.metered' | jq -r '.result["refresh.metered"] // .result.kind // .result.message'; }
until_ok 90 eval '[ "$(snap_metered)" = option-not-found ]'; is "snapd answers, nothing set" "$(snap_metered)" option-not-found
install_hearth
# There is no agent to ask in this VM: the owner may do what polkit asks for.
echo 'polkit.addRule(function(a, s) { if (a.id.indexOf("org.hearth.") == 0 && s.user == "owner") return polkit.Result.YES; });' >/etc/polkit-1/rules.d/00-test.rules
# Ubuntu keeps user namespaces from programs without a profile; Debian, which
# hearthd's sandbox is written for, does not.
sysctl -q kernel.apparmor_restrict_unprivileged_userns=0 2>/dev/null
loginctl enable-linger owner; until_ok 60 test -S "/run/user/$uid/bus"
asuser systemd-run -q --user --unit=session-fakes python3 "$PWD/deferral-lib.py" session /home/owner/calls.log
asuser systemctl --user start hearthd.service || { journalctl -n 40 --no-pager _UID="$uid"; bad "hearthd starts"; finish; }
until_ok 60 test -s /home/owner/.config/hearth/token
port=7380; until_ok 60 curl -s "http://127.0.0.1:$port/"
key=$(curl -s -o /dev/null -w '%{redirect_url}' "http://127.0.0.1:$port/auth?t=$(cat /home/owner/.config/hearth/token)" | sed 's/.*#k=//')
api() { local m=$1 p=$2; shift 2; curl -s --max-time 60 -X "$m" -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' "http://127.0.0.1:$port/api/v1$p" "$@"; }
timers() { systemctl is-active apt-daily.timer apt-daily-upgrade.timer | tr '\n' ' '; }
rows() { api GET /hissa/deferred | jq -r '[.rows[] | .source + ":" + .state] | sort | join(" ")'; }
sources() { api GET /hissa/deferred | jq -r '[.sources[] | .source + ":" + .state] | join(" ")'; }
state() { api GET /hissa/status | jq -r '.network.name + " " + .state'; }
# fetch UNIT: a download as that unit; prints curl's exit code
fetch() { systemd-run -q --wait --collect --unit="$1" curl -s --max-time 8 -o /dev/null http://192.0.2.1/blob; echo $?; }
# as_apt: the same as apt-daily.service itself; prints curl's exit code
as_apt() { systemctl start apt-daily.service 2>/dev/null; systemctl show -P ExecMainStatus apt-daily.service; }
mkdir -p /run/systemd/system/apt-daily.service.d
printf '[Service]\nExecStartPre=\nExecStart=\nExecStart=/usr/bin/curl -s --max-time 8 -o /dev/null http://192.0.2.1/blob\n' >/run/systemd/system/apt-daily.service.d/test.conf
systemctl daemon-reload
rss() { awk '/^VmRSS/ {print $2}' "/proc/$(systemctl show -P MainPID hearth-netd)/status"; }

echo "--- at home"
nmcli -w 20 con up Home >/dev/null
wait_is "NetworkManager's word arrives" 'Home unmetered' state
is "nothing held" "$(timers)$(rows)" 'active active '
is "netd is small" "$([ "$(rss)" -lt 15000 ] && echo yes || rss)" yes

echo "--- on the phone, no profile"
nmcli -w 20 con up Phone >/dev/null; nmcli -w 20 con down Home >/dev/null
wait_is "metered" 'Phone metering' state
is "it only counts" "$(timers)$(rows) $(fetch plain) $(as_apt)" 'active active  0 0'
wait_is "the download is counted" 'yes' eval 'api GET /hissa/apps | jq -r "if ([.apps[]|select(.key==\"unit:plain.service\").session.in]|add // 0) > 5000000 then \"yes\" else \"no\" end"'

echo "--- with a profile that holds updates"
travel=$(api GET /hissa/profiles | jq '.profiles[]|select(.name=="Travel").id'); phone=$(api GET /hissa/networks | jq '.networks[]|select(.name=="Phone").id')
is "assigned" "$(api PUT "/hissa/networks/$phone" -d "{\"profile_id\":$travel}" | jq .applied)" true
wait_is "all held" 'apt:held snap:held software:held docker:held' sources
is "timers stopped" "$(timers)" 'inactive inactive '; is "snapd told" "$(snap_metered)" hold
wait_is "the list" 'apt:waiting sayl:waiting snap:waiting software:waiting' rows
is "Sayl paused" "$(grep -c 'sayl Pause' /home/owner/calls.log)" 1
is "apt's units are blocked, others are not" "$(as_apt) $(fetch packagekit) $(fetch plain2)" '28 28 0'
r=$(api POST /actions/image/pull -d '{"target":"nginx:1"}'); is "a pull waits" "$(jq -r .waiting <<<"$r")" true
is "the engine was not asked" "$(cat /run/pulls.log 2>/dev/null)" ''
curl -s --max-time 20 --unix-socket /run/docker.sock -X POST 'http://x/v1.44/images/create?fromImage=x' | grep -q error; is "docker pull itself is blocked" "$?" 0; rm -f /run/pulls.log

echo "--- hearth-netd killed"
systemctl kill -s KILL hearth-netd; until_ok 20 systemctl -q is-active hearth-netd
wait_is "held again after it" 'apt:held snap:held software:held docker:held' sources
is "and still" "$(timers)$(snap_metered)" 'inactive inactive hold'
wait_is "blocked again" 28 as_apt

echo "--- a cap"
r=$(api PUT "/hissa/profiles/$travel/rules" -d '{"key":"unit:capped.service","action":"allow","session_mb":2}'); is "set" "$(jq -r '.applied // .error' <<<"$r")" true
# Slow enough to outlast some of netd's counter polls (5 s each).
systemd-run -q --wait --collect --unit=capped curl -s --limit-rate 300k --max-time 40 -o /dev/null http://192.0.2.1/blob; is "the download is cut at the cap" "$?" 28
wait_is "the user is told" '*capped*' grep notify /home/owner/calls.log
grep notify /home/owner/calls.log | head -3
is "and stays blocked" "$(fetch capped)" 28

echo "--- no network for a moment"
nmcli -w 20 con down Phone >/dev/null; sleep 3
is "nothing is let go" "$(timers)$(snap_metered)" 'inactive inactive hold'

echo "--- home again"
nmcli -w 20 con up Home >/dev/null
wait_is "timers run" 'active active ' timers; wait_is "snapd as before" option-not-found snap_metered
wait_is "everything released" 'apt:released docker:released sayl:released snap:released software:released' rows
is "the pull ran, at home" "$(cat /run/pulls.log)" '*fromImage=*nginx*Downloaded 5000000*'
is "Sayl goes on" "$(tail -n 1 <<<"$(grep sayl /home/owner/calls.log)")" 'sayl Resume'
wait_is "nothing left behind" '*No such file*' eval 'ls /var/lib/hearth/netd/hold.json 2>&1'
is "told on the page" "$(api GET /hissa/events | jq -r '[.events[].type]|unique|join(" ")')" '*cap_reached*deferred*released*'

echo "--- the user's own snap setting; Hearth is stopped"
snapd -X PUT http://x/v2/snaps/system/conf -d '{"refresh.metered":"hold"}' >/dev/null; wait_is "set by the user" hold snap_metered
nmcli -w 20 con up Phone >/dev/null; nmcli -w 20 con down Home >/dev/null
wait_is "held" 'inactive inactive ' timers
systemctl stop hearth-netd
is "a stopped helper holds nothing" "$(timers)$(snap_metered) $(fetch plain3)" 'active active hold 0'
nft list table inet hissa >/dev/null 2>&1; is "and leaves no table" "$?" 1
is "in the audit log" "$(grep -c '"helper":"netd"' /var/log/hearth/audit.log)" '[1-9]*'
is "netd had no trouble" "$(journalctl -u hearth-netd --no-pager -q -o cat | grep 'level":"\(WARN\|ERROR\)\|level=\(WARN\|ERROR\)\|panic' | head -5)" ''
is "nor hearthd" "$(asuser journalctl --user -u hearthd --no-pager -q -o cat | grep -i 'hissa' | grep -v 'lost hearth-netd\|is not running' | head -5)" ''
finish
