#!/usr/bin/env bash
# Container side of clean.sh (root, in a fresh Debian 13 with Hearth just
# installed): the first start, then Disk space from a scan to a restore.
set -euo pipefail

user=tester uid=1000 home=/home/tester
failures=0
check() {
	local what=$1
	shift
	if "$@" >/dev/null 2>&1; then echo "PASS  $what"; else
		echo "FAIL  $what"
		failures=$((failures + 1))
	fi
}
wait_until() {
	local n=$(($1 * 5))
	shift
	for _ in $(seq "$n"); do "$@" >/dev/null 2>&1 && return 0; sleep 0.2; done
	return 1
}
cfg=$home/.config/hearth
health() { curl -fsS "http://127.0.0.1:$(sed -nE 's/.*"port": *([0-9]+).*/\1/p' $cfg/config.json)/api/v1/health"; }
fusha() { curl -s -X "$1" -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://127.0.0.1:$port/api/v1/fusha/$2"; }

# A project at rest and a large file, before the first scan.
app=$home/code/app
mkdir -p $app/src $app/target/debug $home/Videos
printf '[package]\nname = "app"\nversion = "0.1.0"\n' >$app/Cargo.toml
echo 'fn main() {}' >$app/src/main.rs
head -c 30M /dev/urandom >$app/target/debug/app
printf 'Signature: 8a477f597d28d172789f06886806bc55\n' >$app/target/CACHEDIR.TAG
fallocate -l 600M $home/Videos/film.mkv
echo "the end" >>$home/Videos/film.mkv
find $home/code -exec touch -d '60 days ago' {} +
chown -R $user:$user $home/code $home/Videos
was=$(stat -c '%i %U %a %s %Y' $home/Videos/film.mkv; sha256sum <$home/Videos/film.mkv)

echo "== a fresh install"
check "dpkg has it installed" test "$(dpkg-query -W -f='${Status}' hearth)" = "install ok installed"
echo "  $(dpkg-query -W -f='${Version}' hearth)"
check "hearthd runs by itself for the user" wait_until 30 health
check "it does not run as root" test "$(stat -c %u "/proc/$(runuser -u $user -- env XDG_RUNTIME_DIR=/run/user/$uid systemctl --user show -p MainPID --value hearthd.service)")" = $uid
port=$(sed -nE 's/.*"port": *([0-9]+).*/\1/p' $cfg/config.json)
key=$(curl -s -o /dev/null -w '%{redirect_url}' "http://127.0.0.1:$port/auth?t=$(cat $cfg/token)" | sed 's/.*#k=//')
check "nobody was added to group hearth" test -z "$(getent group hearth | cut -d: -f4)"

echo "== Disk space: scan, plan, hold, restore"
fusha POST scans '{"scope":"user","root":""}' >/dev/null
found() { list=$(fusha GET findings) && jq -e '[.items[] | select(.title == "film.mkv" or (.path // "" | endswith("/code/app/target")))] | length == 2' <<<"$list"; }
check "a scan finds the file and the project's build output" wait_until 60 found
check "only the build output is chosen beforehand" test "$(jq -r '[.items[] | select(.preselect) | .path] | join(",")' <<<"$list")" = $app/target
plan=$(fusha POST plans "$(jq -c '{findings: [.items[] | select(.title == "film.mkv" or (.path // "" | endswith("/code/app/target"))) | .id], mode: "hold"}' <<<"$list")")
check "the plan holds both" test "$(jq -r '[.steps[].method] | join(",")' <<<"$plan")" = hold,hold
check "a plan moves nothing" test -f $home/Videos/film.mkv -a -d $app/target
fusha POST "plans/$(jq .id <<<"$plan")/execute" "$(jq -c '{token, confirm: ""}' <<<"$plan")" >/dev/null
held() { ops=$(fusha GET ops) && jq -e '.held | length == 2' <<<"$ops"; }
check "both are held" wait_until 30 held
check "they left their place, the source stays" test ! -e $home/Videos/film.mkv -a ! -e $app/target -a -f $app/src/main.rs
check "the desktop's Trash knows them" test "$(find $home/.local/share/Trash/info -name '*.trashinfo' | wc -l)" = 2
for id in $(jq '.held[].id' <<<"$ops"); do
	back=$(fusha GET "ops/$id/restore")
	fusha POST "ops/$id/restore" "$(jq -c '{token}' <<<"$back")" >/dev/null
done
none() { fusha GET ops | jq -e '.held | length == 0'; }
check "both are restored" wait_until 30 none
check "the file is the same: number, owner, mode, size, date, content" test "$(stat -c '%i %U %a %s %Y' $home/Videos/film.mkv; sha256sum <$home/Videos/film.mkv)" = "$was"
check "the build output is back" test -f $app/target/debug/app
check "nothing is left in the Trash" test -z "$(find $home/.local/share/Trash/files $home/.local/share/Trash/info -mindepth 1)"

echo "== every new page answers on a machine with nothing on it"
key=$(curl -s -o /dev/null -w '%{redirect_url}' "http://127.0.0.1:$port/auth?t=$(cat $cfg/token)" | sed 's/.*#k=//')
for p in launcher recovery restore restore/full backups config/timeline updates flatpak/rights samba tailnet mcp; do
	c=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $key" "http://127.0.0.1:$port/api/v1/$p")
	check "GET /$p answers without a server error ($c)" test "$c" -ge 200 -a "$c" -lt 500
done
check "the rescue program runs without hearthd" hearth-rescue list

echo "== purge"
said=$(apt-get purge -y -qq hearth 2>&1) || true
check "the package is gone" test -z "$(dpkg-query -W -f='${Status}' hearth 2>/dev/null | grep installed)"
left=$(find /etc /usr /run/systemd /var/lib/systemd -xdev -iname '*hearth*' -not -path '/usr/share/doc/*' 2>/dev/null | sort)
check "no unit, hook, timer or program is left (${left//$'\n'/ })" test -z "$left"
check "no unit of Hearth is running" test -z "$(systemctl list-units --all --plain --no-legend 'hearth*' | grep -v not-found)"
kept=$(ls /var/lib/hearth 2>/dev/null | tr '\n' ' ')
check "what is kept is the user's: history, points, backups (${kept:-nothing})" test -z "$(ls /var/lib/hearth 2>/dev/null | grep -vxE 'confhist|points|backups|removed')"
for d in $kept; do check "and purge says where $d is" grep -q "/var/lib/hearth/$d" <<<"$said"; done
check "the user's own settings stay" test -f $cfg/config.json -a -f $home/.local/share/hearth/hearth.db

if [ "$failures" -gt 0 ]; then
	echo "clean install: $failures failed"
	exit 1
fi
echo "clean install: all checks passed"
