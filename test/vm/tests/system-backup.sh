# Root's own backup (docs/specs/plus.md C4, R10) on a machine with a disk of
# its own for it and a real Docker: layouts.sh bk, and USB=6G for run.sh. An
# app is deployed, backed up and lost with all that Hearth knew. The kit's
# password brings its archive back, and the app's own restore the app.
. ./lib.sh
echo "=== start"
uid=$(id -u owner); port=7380
asowner() { runuser -u owner -- env XDG_RUNTIME_DIR=/run/user/$uid DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$uid/bus "$@"; }
get() { curl -s -H "Authorization: Bearer $key" "http://127.0.0.1:$port/api/v1/$1"; }
post() { curl -s -m 600 -X POST -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:$port/api/v1/$1"; }
root() { asowner hearthd broker-call "$@" 2>&1; }
sys() { get backups/system; }
syswait() { sleep 2; for _ in $(seq 900); do sys | jq -e '.busy | not' >/dev/null && break; sleep 1; done; sys; }
sysact() {
	local p
	p=$(post "actions/sysbackup/$1" "{\"target\":\"system\",\"params\":${2:-{\}},\"preview\":true}")
	post "actions/sysbackup/$1" "{\"target\":\"system\",\"params\":${2:-{\}},\"token\":\"$(jq -r '.token // empty' <<<"$p")\",\"confirm\":\"$(jq -r '.confirm // ""' <<<"$p")\"}"
}
setup() { post backups/system "$(jq -nc --arg u "$1" --argjson s "$2" --arg p "${3:-}" '{target:{kind:"disk",uuid:$u},when:"daily",metered:false,same:$s,keys:{id:"",secret:""},password:$p}')"; }
app() { docker inspect -f '{{.State.Running}}' blog-web-1 2>&1; }

install_hearth
cat >/etc/polkit-1/rules.d/50-test.rules <<'R'
polkit.addRule(function(action, subject) {
	if (action.id.indexOf("org.hearth.") == 0 && subject.user == "owner") { return polkit.Result.YES; }
});
R
loginctl enable-linger owner; systemctl restart polkit "user@$uid"; systemctl start udisks2 docker
for _ in $(seq 120); do curl -fs "http://127.0.0.1:$port/api/v1/health" >/dev/null 2>&1 && break; sleep 1; done
key=$(curl -s -o /dev/null -w '%{redirect_url}' "http://127.0.0.1:$port/auth?t=$(cat /home/owner/.config/hearth/token)" | sed 's/.*#k=//')
dev=/dev/$(lsblk -dno NAME,TRAN | awk '$2 == "usb" {print $1}')
echo 'type=83' | sfdisk -q "$dev"; udevadm settle; mkfs.ext4 -q -L SAFE "${dev}1"
mkfs.ext4 -q -L data /dev/vda2; udevadm settle; udevadm trigger; udevadm settle
uuid=$(blkid -s UUID -o value "${dev}1"); here=$(blkid -s UUID -o value /dev/vda2)

echo "--- an app with data"
mkdir -p /tmp/img/bin /tmp/img/data; cp /bin/busybox /tmp/img/bin/busybox; ln -s busybox /tmp/img/bin/sh
tar -C /tmp/img -c . | docker import - vmt:1 >/dev/null
spec='{"version":1,"name":"blog","services":{"web":{"image":"vmt:1","pull_policy":"never","command":["/bin/busybox","sleep","1000000"],"network_mode":"none","volumes":[{"type":"volume","source":"data","target":"/data"}]}},"volumes":{"data":{}}}'
r=$(root stack.deploy "{\"spec\":$spec,\"ack_flags\":[]}"); is "the app is deployed" "$(app)" true; [ "$(app)" = true ] || echo "$r"
docker exec blog-web-1 /bin/busybox sh -c 'echo precious >/data/post'
r=$(root stack.backup '{"name":"blog","stop_first":true,"keep":7,"include":[]}'); echo "$r" | tail -n 1 | cut -c1-300
sum=$(sha256sum </var/lib/hearth/backups/blog/*.tar.zst); is "it has an archive" "$(ls /var/lib/hearth/backups/blog)" '*.tar.zst*'

echo "--- the disk"
is "the same disk is told and refused" "$(setup "$here" false | jq -r '"\(.code) \(.detail)"')" 'same vda'
[ ! -e /var/lib/hearth/sysbackup/plan.json ] && ok "and nothing is set up" || bad "a refused setup stays"
r=$(setup "$uuid" false); is "another one is taken" "$(jq -r .code <<<"$r")" ''; [ -n "$(jq -r .code <<<"$r")" ] && echo "$r"
is "it is let go of" "$(findmnt -no TARGET -S "UUID=$uuid")" ''
k=$(post backups/system/kit ''); pw=$(jq -r .password <<<"$k"); jq -r .text <<<"$k" >/root/kit.txt
post backups/system/kit/saved "$(jq -nc --arg t "$(tail -c 10 <<<"$pw")" '{tail:$t}')" >/dev/null; r=$(syswait)
is "the first run is stored and proven" "$(jq -r '"\(.runs[0].result) \(.proven > 0) \(.trouble | length)"' <<<"$r")" 'ok true 0'; jq -c '[.runs[0], .tests, .trouble]' <<<"$r" | cut -c1-600
is "it holds the app's archive" "$(jq -r '[.stored[0].archives[].app] | unique | join(" ")' <<<"$r")" blog
is "the disk is let go of again" "$(findmnt -no TARGET -S "UUID=$uuid")" ''
sysact rehearse >/dev/null; r=$(syswait)
is "a full rehearsal passes" "$(jq -r '"\(.tests[0].kind) \(.tests[0].result)"' <<<"$r")" 'rehearsal ok'

echo "--- the unit is stopped in the middle"
head -c 500000000 /dev/urandom >/var/lib/hearth/backups/blog/20250101T000000Z.tar.zst; chmod 600 /var/lib/hearth/backups/blog/20250101T000000Z.tar.zst
sysact run >/dev/null
for _ in $(seq 600); do sys | jq -e '.progress.phase == "save" and .progress.bytes > 50000000' >/dev/null && break; sleep 0.2; done
is "it is at work" "$(sys | jq -r '.progress.phase')" save
systemctl kill --kill-whom=all --signal KILL hearth-system-backup.service; sleep 3; systemctl reset-failed hearth-system-backup.service
rm -f /var/lib/hearth/backups/blog/20250101T000000Z.tar.zst
sysact run >/dev/null; r=$(syswait)
is "the next run says so and stores all" "$(jq -r '"\(.runs[0].result) \(.runs[1].code)"' <<<"$r")" 'ok cut'
snap=$(jq -r '.stored[0].snapshot' <<<"$r")

echo "--- everything Hearth had is lost"
root stack.remove '{"name":"blog","remove_volumes":true,"typed_name":"blog"}' | tail -n 1 | cut -c1-300
is "the app is gone" "$(app)" '*o such*'
systemctl stop hearth-broker; rm -rf /var/lib/hearth/sysbackup /var/lib/hearth/backups /var/lib/hearth/stacks
is "a backup is there: it asks for its password" "$(setup "$uuid" false | jq -r .code)" password
is "with the kit's it is known again" "$(setup "$uuid" false "$pw" | jq -r .code)" ''
sysact restore "{\"snapshot\":\"$snap\"}" >/dev/null; r=$(syswait)
is "the archive is put back" "$(jq -r '"\(.answer.code)\([.answer.put[].app] | unique | join(" "))"' <<<"$r")" blog
a=$(basename /var/lib/hearth/backups/blog/*.tar.zst); is "the same as it was" "$(sha256sum </var/lib/hearth/backups/blog/"$a")" "$sum"
r=$(root stack.restore.preview "{\"name\":\"blog\",\"archive\":\"$a\"}"); tok=$(grep -o '"token":"[^"]*"' <<<"$r" | cut -d'"' -f4)
[ -n "$tok" ] || echo "$r" | cut -c1-400
r=$(root stack.restore "{\"name\":\"blog\",\"archive\":\"$a\",\"token\":\"$tok\",\"typed_name\":\"blog\",\"ack_flags\":[]}"); echo "$r" | tail -n 1 | cut -c1-300
for _ in $(seq 60); do [ "$(app)" = true ] && break; sleep 1; done
is "the app runs again" "$(app)" true
is "with its data" "$(docker exec blog-web-1 /bin/busybox cat /data/post 2>&1)" precious

echo "--- the kit's own commands, without Hearth"
grep -E '^ *sudo (mkdir|mount|restic) ' /root/kit.txt | sed 's/^ *sudo //' >/root/commands; cat /root/commands
is "there are four of them" "$(wc -l </root/commands)" 4
while read -r line; do bash -c "$line" <<<"$pw" 2>&1 | tail -n 2; done </root/commands
is "they bring the archive back too" "$(sha256sum </home/restored/var/lib/hearth/backups/blog/"$a")" "$sum"
umount /media/disk
journalctl -b --no-pager -o cat | grep -qF -- "$pw" && bad "the password is in the journal" || ok "the password is in no log"
grep -raqF -- "$pw" /var/lib/hearth/audit.jsonl /home/owner/.local/share/hearth && bad "the password is in a log of Hearth's" || ok "nor in Hearth's"
finish
