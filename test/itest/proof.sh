# shellcheck shell=bash
# Read by check.sh after backups.sh, whose helpers it uses too.
# Whether backups can be trusted (docs/specs/plus.md C4, R10): each kind of
# damage is found by the right test, repaired, and told; the recovery kit works
# where there is no Hearth (kit.sh, in a container of its own); and root's own
# backup of what a user cannot read goes to S3 and REST and back. A disk of its
# own and a real app are in test/vm/tests/backups.sh.
echo "== backups that are proven (R10)"
key=$(api_key)
bh=/home/$user/pk
kitout=/root/kit-out; rm -rf $kitout; mkdir -p $kitout
install -d -o "$user" -g "$user" "$bh" "$bh/Documents"
# shellcheck disable=SC2016
asuser sh -c "cd $bh/Documents && for i in \$(seq 40); do head -c 60000 /dev/urandom >f\$i; done && head -c 40000000 /dev/urandom >large && printf 'x' >'odd [n] * \$HOME' && chmod 640 f1 && sqlite3 notes.db 'create table t(a); insert into t values(1)'"
: >/tmp/fb-args
# tail puts each process on lines of its own, so nothing of another one follows.
(while :; do tail -v -n +1 /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' ' ' | grep -ao 'restic.*' >>/tmp/fb-args || true; sleep 0.2; done) &
fbwatch=$!
pbackup() { fb "" | jq -c --arg i "$id" '.backups[] | select(.id == $i)'; }
ptest() { post actions/backup/test "{\"target\":\"$id\",\"params\":{}}" >/dev/null; fbwait test "$id" >/dev/null; pbackup; }
pmend() {
	local tok
	tok=$(post actions/backup/mend "{\"target\":\"$id\",\"params\":{},\"preview\":true}" | jq -r .token)
	post actions/backup/mend "{\"target\":\"$id\",\"params\":{},\"token\":\"$tok\",\"confirm\":\"$1\"}" >/dev/null
	fbwait run "$id" >/dev/null; pbackup
}

install -d -o "$user" -g "$user" /srv/fb
id=$(fbmake proof '{"kind":"folder","path":"/srv/fb/proof"}')
check "it is set up" grep -qE '^b[0-9a-f]{12}$' <<<"$id"
fbsays "the first run is stored" '.result == "ok"' "$(fbrun "$id")"
for _ in $(seq 120); do pbackup | jq -e '.proven > 0' >/dev/null && break; sleep 1; done
r=$(pbackup)
fbsays "its tests follow by themselves, and the restore is proven" '.proven > 0 and .trouble == [] and ([.tests[] | select(.result == "ok") | .kind] | unique == ["data","sample","structure"])' "$r"
r=$(post actions/backup/rehearse "{\"target\":\"$id\",\"params\":{\"to\":\"/home/$user\"}}"); fbwait test "$id" >/dev/null
r=$(pbackup); x=$(jq -c '[.tests[] | select(.kind == "rehearsal")][0]' <<<"$r")
fbsays "a rehearsal brings all back and says how long it took, or that there is no room" '.result == "ok" and .files >= 43 and .ended > .started or .code == "no_room"' "$x"
check "it leaves nothing behind" test -z "$(find "/home/$user" -maxdepth 1 -name 'hearth-*')"
cp -a /srv/fb/proof $kitout/repo; cp /tmp/fb-proof.txt $kitout/kit.txt; cp /tmp/fb-proof.pw $kitout/pw
(cd "$bh" && find . -type f -exec sha256sum {} + | sort) >$kitout/sums; echo "$bh" >$kitout/home

echo "-- damage"
packs=$(find /srv/fb/proof/data -type f -size +1M)
for p in $packs; do # one byte in the middle of each
	b=$(($(stat -c %s "$p") / 2)); chmod u+w "$p"
	o=$(dd if="$p" bs=1 skip=$b count=1 status=none | od -An -tu1 | tr -d ' ')
	# shellcheck disable=SC2059
	printf "\\$(printf %03o $((o ^ 1)))" | dd of="$p" bs=1 seek=$b count=1 conv=notrunc status=none
done
# A slice holds a few packs only: test until each had its turn, or it is found.
for _ in $(seq 60); do r=$(ptest); jq -e '[.tests[] | select(.kind == "data")][0].result == "failed"' >/dev/null <<<"$r" && break; done
fbsays "a flipped byte: the test that reads the data finds it" '[.tests[] | select(.kind == "data")][0] | .result == "failed" and .code == "damaged"' "$r"
fbsays "it is urgent" '.trouble[] | select(.kind == "broken" and .severity == "crit")' "$r"
fbsays "and Home says so" '.items[] | select(.kind == "broken" and .severity == "crit")' "$(fb /attention)"
fbsays "what was not tested is not shown as passed" '[.tests[] | select(.result == "ok" and .code != "")] == []' "$r"
word=$(post actions/backup/mend "{\"target\":\"$id\",\"params\":{},\"preview\":true}" | jq -r .confirm)
r=$(pmend "$word")
fbsays "repaired from what is still here" '.runs[0].mended and .runs[0].result == "ok" and ([.trouble[] | select(.kind == "broken")] == [])' "$r"
check "restic finds nothing any more" asuser env RESTIC_PASSWORD_FILE=/tmp/fb-proof.pw restic -r /srv/fb/proof check --read-data

rm -f "$(find /srv/fb/proof/data -type f -size +1M | head -n 1)"
r=$(ptest)
fbsays "a missing pack file: the test of the structure finds it" '[.tests[] | select(.kind == "structure")][0] | .result == "failed" and .code == "damaged"' "$r"
r=$(pmend "$word")
fbsays "repaired" '.runs[0].mended and ([.trouble[] | select(.kind == "broken")] == [])' "$r"

keys=/home/$user/.config/hearth/backup-keys.json
cp -a "$keys" /tmp/fb-keys
jq --arg i "$id" '.[$i].password = "wrong-wrong-wrong"' /tmp/fb-keys >"$keys"
r=$(ptest)
fbsays "a wrong password: said as such, by every test" '[.tests[:3][] | select(.code == "password" and .result != "ok")] | length == 3' "$r"
fbsays "and it is urgent" '.trouble[] | select(.kind == "broken" and .severity == "crit" and .code == "password")' "$r"
cat /tmp/fb-keys >"$keys"; rm -f /tmp/fb-keys
fbsays "with the right one all is well" '.trouble == []' "$(ptest)"

mv /srv/fb/proof /srv/fb/away
r=$(ptest)
fbsays "a backup that is gone does not pass" '[.tests[:3][] | select(.result == "ok")] == []' "$r"
mv /srv/fb/away /srv/fb/proof
ptest >/dev/null

echo "== root's own backup (R10)"
sys() { fb /system; }
sysact() { # sysact NAME [PARAMS]
	local p tok
	p=$(post "actions/sysbackup/$1" "{\"target\":\"system\",\"params\":${2:-{\}},\"preview\":true}")
	tok=$(jq -r '.token // empty' <<<"$p")
	post "actions/sysbackup/$1" "{\"target\":\"system\",\"params\":${2:-{\}},\"token\":\"$tok\",\"confirm\":\"$(jq -r '.confirm // ""' <<<"$p")\"}"
}
syswait() { for _ in $(seq 240); do sys | jq -e '.busy | not' >/dev/null && break; sleep 0.5; done; sys; }
sysset() { # sysset TARGET KEYS [PASSWORD]
	post backups/system "$(jq -nc --argjson t "$1" --argjson k "$2" --arg p "${3:-}" '{target:$t,when:"daily",metered:true,same:false,keys:$k,password:$p}')"
}
arch=20261106T000000Z
install -d -m 700 /var/lib/hearth/backups/probe
head -c 3000000 /dev/urandom >/var/lib/hearth/backups/probe/$arch.tar.zst
chmod 600 /var/lib/hearth/backups/probe/*
sum=$(sha256sum </var/lib/hearth/backups/probe/$arch.tar.zst)
jq -nc --arg a "$arch.tar.zst" --arg h "${sum%% *}" '{version:1,stack:"probe",archive:$a,created:"2026-11-06T00:00:00Z",sha256:$h,size:3000000,stopped_first:true,keep:7,spec_sha256:"",spec:{},volumes:[],binds:[],secrets:[]}' >/var/lib/hearth/backups/probe/$arch.json
install -d -o "$user" -g "$user" /srv/fb/rest
printf 'fbuser:%s\n' "{SHA}$(printf %s sys-rest-secret-1 | openssl dgst -sha1 -binary | base64)" >/srv/fb/rest/.htpasswd; chown "$user" /srv/fb/rest/.htpasswd
setsid setpriv --reuid "$user" --regid "$user" --clear-groups restic-rest-server --path /srv/fb/rest --listen 127.0.0.1:8300 >/tmp/fb-rest.log 2>&1 &
setsid moto_server -H 127.0.0.1 -p 8301 >/tmp/fb-moto.log 2>&1 &
for _ in $(seq 100); do curl -s -o /dev/null http://127.0.0.1:8301/ && curl -s -o /dev/null http://127.0.0.1:8300/ && break; sleep 0.2; done
rest='{"kind":"rest","url":"http://127.0.0.1:8300/sys/"}'; restkeys='{"id":"fbuser","secret":"sys-rest-secret-1"}'
s3='{"kind":"s3","url":"http://127.0.0.1:8301","bucket":"sysbucket","region":"us-east-1"}'; s3keys='{"id":"sys-key-id","secret":"sys-s3-secret-1"}'

fbsays "it is not set up at first" '.plan == null and .trouble == []' "$(sys)"
check "its timer waits" systemctl is-active hearth-system-backup.timer
fbsays "without the administrator's yes nothing is set up" '.code == "refused"' "$(sysset "$rest" "$restkeys")"
check "and nothing is kept" test ! -e /var/lib/hearth/sysbackup/secret.json
cat >/etc/polkit-1/rules.d/50-hearth-itest-sys.rules <<'RULES'
polkit.addRule(function(action, subject) {
	if (action.id == "org.hearth.backup.system" && subject.user == "tester") {
		return polkit.Result.YES;
	}
});
RULES
sleep 1
for bad in '{"kind":"folder","path":"/etc"}' '{"kind":"disk","uuid":"../../etc"}' '{"kind":"disk","uuid":"1111-2222","path":"etc"}' '{"kind":"sftp","host":"h","user":"u","path":"p"}'; do
	fbsays "refused: $bad" '.code == "bad"' "$(sysset "$bad" '{}')"
	check "by the broker too" call_says 'not valid\|bad\|target' backup.system.setup "{\"target\":$bad,\"when\":\"daily\"}"
done
fbsays "a disk that is not there" '.code == "disk"' "$(sysset '{"kind":"disk","uuid":"1111-2222"}' '{}')"
fbsays "REST: a wrong password is told apart" '.code == "denied"' "$(sysset "$rest" '{"id":"fbuser","secret":"not-it-at-all"}')"
fbsays "REST: it is made" '.code == ""' "$(sysset "$rest" "$restkeys")"
fbsays "nothing runs before the kit is saved" '.trouble[0].kind == "kit_missing" and .runs == []' "$(sys)"
fbsays "asked for, it says so" '.done == null' "$(sysact run)"
k=$(post backups/system/kit ''); syspw=$(jq -r .password <<<"$k"); echo "$syspw" >/tmp/fb-system.pw
fbsays "the kit has a page of its own" '.name == "hearth-recovery-kit-system.txt" and (.text | contains("sudo -E restic"))' "$k"
fbsays "a wrong end of the password is refused" '.code == "tail"' "$(post backups/system/kit/saved '{"tail":"abcdefgh"}')"
post backups/system/kit/saved "$(jq -nc --arg t "$(tail -c 10 /tmp/fb-system.pw)" '{tail:$t}')" >/dev/null
sleep 1; r=$(syswait)
fbsays "then the first run and its tests go by themselves" '.runs[0].result == "ok" and .proven > 0 and .trouble == []' "$r"
fbsays "it knows which archives it holds" '[.stored[0].archives[] | select(.app == "probe")] | length >= 1' "$r"
RESTIC_PASSWORD=$syspw RESTIC_REST_USERNAME=fbuser RESTIC_REST_PASSWORD=sys-rest-secret-1 restic --no-cache -r "rest:http://127.0.0.1:8300/sys/" ls latest >/tmp/sys-ls
check "the config history is in it" grep -q '^/var/lib/hearth/confhist/snaps/' /tmp/sys-ls
check "the package lists too" grep -q '^/var/lib/hearth/points/.*/point.json' /tmp/sys-ls
check "but no package files" not grep -q '^/var/lib/hearth/points/debs/' /tmp/sys-ls
check "its folder is root's" test "$(stat -c '%U %a' /var/lib/hearth/sysbackup)" = "root 700"
check "its secrets too" test "$(stat -c '%U %a' /var/lib/hearth/sysbackup/secret.json)" = "root 600"
exposure=$(systemd-analyze security --no-pager hearth-system-backup.service | tail -n 1); echo "  $exposure"
check "unit exposure level at most 3.0" test "$(sed -nE 's/.*: ([0-9.]+) .*/\1/p' <<<"$exposure" | tr -d .)" -le 30

echo "-- S3, and back"
fbsays "S3: it is made" '.code == ""' "$(sysset "$s3" "$s3keys")"
k=$(post backups/system/kit ''); syspw=$(jq -r .password <<<"$k"); echo "$syspw" >/tmp/fb-system3.pw
check "another place has another password" not cmp -s /tmp/fb-system.pw /tmp/fb-system3.pw
post backups/system/kit/saved "$(jq -nc --arg t "$(tail -c 10 /tmp/fb-system3.pw)" '{tail:$t}')" >/dev/null
sleep 1; r=$(syswait)
fbsays "S3: a run is stored" '.runs[0].result == "ok"' "$r"
snap=$(jq -r '.stored[0].snapshot' <<<"$r")
# The disk is lost: Hearth starts anew with what the kit says.
sysact forget >/dev/null
fbsays "forgotten" '.plan == null' "$(sys)"
check "its secrets are gone" test ! -e /var/lib/hearth/sysbackup/secret.json
rm -rf /var/lib/hearth/backups/probe
# A disk of its own for the app backups, as on a machine with a small root:
# restored archives go there, and it is that one that needs the room.
mkdir -p -m 0700 /var/lib/hearth/backups; mount -t tmpfs -o size=2g,mode=700 tmpfs /var/lib/hearth/backups
systemctl stop hearth-broker.service # it sees mounts from when it started
fbsays "one is there: its password is needed" '.code == "password"' "$(sysset "$s3" "$s3keys")"
fbsays "with it all is known again" '.code == ""' "$(sysset "$s3" "$s3keys" "$syspw")"
fbsays "a run that is not there is refused" '.done == null' "$(sysact restore "{\"snapshot\":\"$(printf '0%.0s' $(seq 64))\"}")"
sysact restore "{\"snapshot\":\"$snap\"}" >/dev/null; sleep 1; r=$(syswait)
fbsays "the archives come back" '.answer.do == "restore" and .answer.code == "" and ([.answer.put[] | select(.app == "probe")] | length == 1)' "$r"
check "the same as before" test "$(sha256sum </var/lib/hearth/backups/probe/$arch.tar.zst)" = "$sum"
check "root's alone" test "$(stat -c '%U %a' /var/lib/hearth/backups/probe/$arch.tar.zst)" = "root 600"
fbsays "the app's own restore finds it" ".archives[] | select(.archive == \"$arch.tar.zst\" or . == \"$arch.tar.zst\")" "$(pkgs_api app-backups/probe)"
echo mine >/var/lib/hearth/backups/probe/$arch.tar.zst
sysact restore "{\"snapshot\":\"$snap\"}" >/dev/null; sleep 1; r=$(syswait)
fbsays "what is there is never replaced" '(.answer.put // [] | map(select(.app == "probe")) | length) == 0 and (.answer.kept | length) >= 1' "$r"
check "really" grep -qx mine /var/lib/hearth/backups/probe/$arch.tar.zst

pkill -f moto_server
sysact run >/dev/null; sleep 1
fbsays "a server that is gone is said" '.runs[0].result == "failed" and .runs[0].code == "offline"' "$(syswait)"

echo "-- secrets"
kill $fbwatch
check "root's restic was seen at work" grep -q 'backup --tag hearth' /tmp/fb-args
for p in "$(cat /tmp/fb-proof.pw)" "$(cat /tmp/fb-system.pw)" "$(cat /tmp/fb-system3.pw)" sys-rest-secret-1 sys-s3-secret-1; do
	[ ${#p} -ge 10 ] || { check "a secret to look for" false; continue; }
	n=$(cut -c1-4 <<<"$p")
	check "$n...: not in any argument" not grep -aqF -- "$p" /tmp/fb-args
	check "$n...: not in a log" not sh -c "journalctl --no-pager -o cat | grep -qF -- '$p'"
	check "$n...: not in an audit log or hearthd's data" not grep -raqF -- "$p" /var/lib/hearth/audit.jsonl "/home/$user/.local/share/hearth" /var/log
	check "$n...: the page's status has it not" not grep -qF -- "$p" <<<"$(sys)$(fb "")"
done
rm -f /etc/polkit-1/rules.d/50-hearth-itest-sys.rules
pkill -f restic-rest-server
tok=$(post actions/backup/forget "{\"target\":\"$id\",\"params\":{},\"preview\":true}" | jq -r .token)
post actions/backup/forget "{\"target\":\"$id\",\"params\":{},\"token\":\"$tok\",\"confirm\":\"FORGET\"}" >/dev/null
systemctl stop hearth-broker.service
umount /var/lib/hearth/backups
rm -rf /srv/fb "$bh" /tmp/fb-* /tmp/sys-ls /var/lib/hearth/backups/probe
