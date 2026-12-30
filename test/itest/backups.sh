# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# Backups of the user's files (docs/specs/plus.md C4, R9): real runs of
# Debian's restic against servers on this machine, with no account anywhere.
# A second disk, NTFS, LUKS and a machine that is turned off in the middle are
# in test/vm/tests/backups.sh, since a container has no disks of its own.
echo "== backups of files (R9)"
key=$(api_key)
bh=/home/$user/bk
fb() { pkgs_api "backups$1"; }
fbsays() { # fbsays NAME JQ JSON
	check "$1" jq -e "$2" <<<"$3"
	jq -e "$2" >/dev/null 2>&1 <<<"$3" || echo "  $3" | head -c 800
}
fbwait() { # fbwait DO ID: the answer of a job when it has ended
	local i
	for i in $(seq 240); do
		if [ "$(fb "" | jq -r '.job.backup // "none"')" = none ]; then fb "/ended/$1?backup=$2"; return; fi
		sleep 0.5
	done
	echo '{"answer":{"code":"timeout"}}'
}
fbmake() { # fbmake NAME TARGET [KEYS]: sets one up and prints its ID, or the answer that stopped it
	local id a kit
	id=$(post backups "$(jq -nc --arg n "$1" --arg h "$bh" --argjson t "$2" --argjson k "${3:-null}" \
		'{plan:{id:"",name:$n,folders:[$h],skip:[],target:$t,when:"hand",hour:12,metered:true,leave_out:true,keep:{daily:7,weekly:4,monthly:12},weeks:8,same:true},keys:($k // {}),password:""}')" | jq -r '.id // empty')
	[ -n "$id" ] || { echo "not saved"; return; }
	for a in place init; do
		post "backups/plans/$id/$a" '' >/dev/null
		a=$(fbwait "$a" "$id")
		[ "$(jq -r '.answer.code' <<<"$a")" = "" ] || { jq -c '.answer' <<<"$a"; return; }
	done
	kit=$(post "backups/plans/$id/kit" '')
	jq -r .password <<<"$kit" >"/tmp/fb-$1.pw"
	jq -r .text <<<"$kit" >"/tmp/fb-$1.txt"
	post "backups/plans/$id/kit/saved" "$(jq -nc --arg t "$(tail -c 10 "/tmp/fb-$1.pw")" '{tail:$t,where:"paper"}')" >/dev/null
	echo "$id"
}
fbrun() { # fbrun ID: one run and its record
	[[ $1 == b[0-9a-f]* ]] || { echo "\"no backup: ${1//\"/}\""; return; }
	post actions/backup/run "{\"target\":\"$1\",\"params\":{}}" >/dev/null
	fbwait run "$1" >/dev/null
	fb "" | jq -c --arg i "$1" '.backups[] | select(.id == $i) | .runs[0]'
}

install -d -o "$user" -g "$user" "$bh" "$bh/Documents" "$bh/site" "$bh/site/node_modules/x" "$bh/.cache-not"
asuser sh -c "cd $bh && echo hello >Documents/a.txt && printf 'x' >'Documents/odd [n] * \$HOME' && echo '{}' >site/package.json && head -c 1500000 /dev/urandom >site/node_modules/x/big.js && head -c 60000000 /dev/urandom >Documents/large"
fbsays "restic is there, and no backup yet" '.restic and .rclone and .backups == [] and (.defaults.folders | length) == 1' "$(fb "")"
fbsays "the disks can be asked for" 'type == "array"' "$(fb /disks)"

# Whoever runs a command shows its arguments to every user: look all the time.
: >/tmp/fb-args
# tail puts each process on lines of its own, so nothing of another one follows.
(while :; do tail -v -n +1 /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' ' ' | grep -ao 'restic.*' >>/tmp/fb-args || true; sleep 0.2; done) &
fbwatch=$!

echo "-- a folder"
install -d -o "$user" -g "$user" /srv/fb
id=$(fbmake folder '{"kind":"folder","path":"/srv/fb/one"}')
check "it is set up" grep -qE '^b[0-9a-f]{12}$' <<<"$id"
r=$(fbrun "$id")
fbsays "the first run is stored" '.result == "ok" and .files >= 4 and .pruned and .added > 60000000' "$r"
# Hearth's own file, written anew for each run so that a test can tell how old a
# run is, is not counted as changed (P-155).
fbsays "the second one adds nearly nothing" '.result == "ok" and .changed == 0 and .added < 100000' "$(fbrun "$id")"
check "the worker's files are gone" test -z "$(find /home/"$user"/.local/share/hearth/backups -name 'work-*.json')"
check "what git and Fusha call rebuildable stays out" jq -e '[.left[].why] | index("rebuilt")' <<<"$(fb "/plans/$id/look")"

echo "-- the kit's own commands, without Hearth"
# The password by its file: the journal keeps the command line of whoever
# opens a session, and this test's own must not be what it finds below.
cmd=$(grep -o 'restic -r .*restore latest.*' /tmp/fb-folder.txt)
rm -rf "/home/$user/restored"
# The commands are the user's to type; here a shell types them.
check "they restore everything" asuser env RESTIC_PASSWORD_FILE=/tmp/fb-folder.pw HOME="/home/$user" bash -c "$cmd"
check "the files are the same" test "$(cd "$bh" && find . -path ./site/node_modules -prune -o -type f -exec sha256sum {} + | sort)" = "$(cd "/home/$user/restored$bh" 2>/dev/null && find . -type f -exec sha256sum {} + | sort)"
rm -rf "/home/$user/restored"

echo "-- servers"
install -d -m 700 -o "$user" -g "$user" "/home/$user/.ssh"
asuser ssh-keygen -q -t ed25519 -N '' -f "/home/$user/.ssh/id_ed25519"
install -m 600 -o "$user" -g "$user" "/home/$user/.ssh/id_ed25519.pub" "/home/$user/.ssh/authorized_keys"
mkdir -p /run/sshd; /usr/sbin/sshd -o Port=2222 -o ListenAddress=127.0.0.1 -o PasswordAuthentication=no
sftp=$(jq -nc --arg u "$user" '{kind:"sftp",host:"localhost",port:2222,user:$u,path:"fb-sftp"}')
fbsays "a server that ssh does not know is not trusted" '.code == "host_key"' "$(fbmake unknown "$sftp")"
asuser sh -c "ssh-keyscan -p 2222 localhost 2>/dev/null >>/home/$user/.ssh/known_hosts"
id=$(fbmake sftp "$sftp")
fbsays "SFTP: a run is stored" '.result == "ok"' "$(fbrun "$id")"

install -d -o "$user" -g "$user" /srv/fb/rest
printf 'fbuser:%s\n' "{SHA}$(printf %s fb-rest-secret-1 | openssl dgst -sha1 -binary | base64)" >/srv/fb/rest/.htpasswd; chown "$user" /srv/fb/rest/.htpasswd
setsid setpriv --reuid "$user" --regid "$user" --clear-groups restic-rest-server --path /srv/fb/rest --listen 127.0.0.1:8300 >/tmp/fb-rest.log 2>&1 &
setsid moto_server -H 127.0.0.1 -p 8301 >/tmp/fb-moto.log 2>&1 &
for _ in $(seq 100); do curl -s -o /dev/null http://127.0.0.1:8301/ && curl -s -o /dev/null http://127.0.0.1:8300/ && break; sleep 0.2; done
fbsays "REST: a wrong password is told apart" '.code == "denied"' "$(fbmake wrong '{"kind":"rest","url":"http://127.0.0.1:8300/fb/"}' '{"id":"fbuser","secret":"not-it-at-all"}')"
id=$(fbmake rest '{"kind":"rest","url":"http://127.0.0.1:8300/fb/"}' '{"id":"fbuser","secret":"fb-rest-secret-1"}')
fbsays "REST: a run is stored" '.result == "ok"' "$(fbrun "$id")"
id=$(fbmake s3 '{"kind":"s3","url":"http://127.0.0.1:8301","bucket":"fbbucket","region":"us-east-1","path":"a"}' '{"id":"fb-key-id","secret":"fb-s3-secret-1"}')
fbsays "S3: a run is stored" '.result == "ok"' "$(fbrun "$id")"
pkill -f moto_server
fbsays "S3: a server that is gone is not a lost backup" '.result == "failed" and .code == "offline"' "$(fbrun "$id")"

asuser sh -c "mkdir -p /home/$user/.config/rclone && printf '[box]\ntype = local\n' >/home/$user/.config/rclone/rclone.conf"
fbsays "rclone: its remotes are offered" 'index("box")' "$(fb /remotes)"
id=$(fbmake rclone '{"kind":"rclone","remote":"box","path":"srv/fb/cloud"}')
fbsays "rclone: a run is stored" '.result == "ok"' "$(fbrun "$id")"

echo "-- cut off in the middle"
id=$(fb "" | jq -r '.backups[] | select(.name == "folder") | .id')
asuser sh -c "head -c 300000000 /dev/urandom >$bh/Documents/larger"
post actions/backup/run "{\"target\":\"$id\",\"params\":{}}" >/dev/null
for _ in $(seq 200); do fb "" | jq -e '.job.progress.phase == "save" and .job.progress.bytes > 20000000' >/dev/null && break; sleep 0.1; done
unit=$(asuser systemctl --user list-units --no-legend --plain 'hearth-pkg-*' | awk '{print $1; exit}')
check "it runs in a unit of the user's own, with little weight" test "$(asuser systemctl --user show -p Nice --value "$unit")" = 19
check "and a limit on its memory" test "$(asuser systemctl --user show -p MemoryMax --value "$unit")" -le 1300000000
asuser systemctl --user kill --signal KILL hearthd.service
asuser systemctl --user kill --kill-whom=all --signal KILL "$unit"
sleep 4
for _ in $(seq 60); do curl -fs "http://127.0.0.1:$port/api/v1/health" >/dev/null && break; sleep 0.5; done
key=$(api_key)
fbsays "the page says that it was cut off" '[.backups[] | select(.name == "folder") | .runs[0]][0] | .result == "failed" and .code == "cut"' "$(fb "")"
fbsays "and that is no reason for an alarm" '[.backups[] | select(.name == "folder") | .trouble[]] == []' "$(fb "")"
fbsays "the next run removes the stale lock and stores all" '.result == "ok" and .files >= 5' "$(fbrun "$id")"
check "nothing that was stored is lost" asuser env RESTIC_PASSWORD_FILE=/tmp/fb-folder.pw restic -r /srv/fb/one check --read-data
check "all runs are there" test "$(asuser env RESTIC_PASSWORD_FILE=/tmp/fb-folder.pw restic -r /srv/fb/one snapshots --json | jq length)" -ge 1

echo "-- hearthd restarts, the run goes on"
asuser sh -c "head -c 300000000 /dev/urandom >$bh/Documents/larger"
post actions/backup/run "{\"target\":\"$id\",\"params\":{}}" >/dev/null
for _ in $(seq 200); do fb "" | jq -e '.job.progress.phase == "save"' >/dev/null && break; sleep 0.1; done
asuser systemctl --user restart hearthd.service
for _ in $(seq 60); do curl -fs "http://127.0.0.1:$port/api/v1/health" >/dev/null && break; sleep 0.5; done
key=$(api_key)
fbwait run "$id" >/dev/null
fbsays "its result arrives" '[.backups[] | select(.name == "folder") | .runs[0]][0] | .result == "ok" and .changed == 1' "$(fb "")"

echo "-- far more changes than usual"
asuser sh -c "mkdir $bh/many && cd $bh/many && for i in \$(seq 500); do echo \$i >f\$i; done"
fbrun "$id" >/dev/null
rm -rf "$bh/many"
fbsays "half of the files gone: old runs stay" '.unusual and (.pruned | not) and .gone >= 490' "$(fbrun "$id")"
fbsays "and Home says so" '.items[] | select(.kind == "unusual" and .severity == "crit")' "$(fb /attention)"
post actions/backup/clear "{\"target\":\"$id\",\"params\":{}}" >/dev/null
fbsays "until the user has looked" '[.items[] | select(.kind == "unusual")] == []' "$(fb /attention)"

echo "-- secrets"
kill $fbwatch
check "restic was seen at work" grep -q 'backup --tag hearth' /tmp/fb-args
data=/home/$user/.local/share/hearth
for s in /tmp/fb-*.pw; do
	p=$(cat "$s"); [ ${#p} -ge 30 ] || { check "a password in $s" false; continue; }
	check "$(basename "$s" .pw): not in any argument" not grep -aqF -- "$p" /tmp/fb-args
	check "$(basename "$s" .pw): not in a log" not sh -c "journalctl --no-pager -o cat | grep -qF -- '$p'"
	check "$(basename "$s" .pw): not in Hearth's data, its audit log included" not grep -ralF -- "$p" "$data" /var/log
done
for p in fb-rest-secret-1 fb-s3-secret-1; do
	check "$p: not in any argument" not grep -aqF -- "$p" /tmp/fb-args
	check "$p: not in a log or the data" not sh -c "journalctl --no-pager -o cat | grep -qF -- '$p' || grep -raqF -- '$p' '$data'"
	check "$p: the page never gets it back" not grep -qF -- "$p" <<<"$(fb "")"
done
pkgs_api backup/export >/tmp/fb-export 2>/dev/null
check "an export was made" test -s /tmp/fb-export
check "the export holds no password" not sh -c 'cat /tmp/fb-*.pw | grep -aqFf - /tmp/fb-export'
check "the keys are in a file of the user alone" test "$(stat -c '%a %U' "/home/$user/.config/hearth/backup-keys.json")" = "600 $user"
r=$(post backups "{\"plan\":{\"id\":\"\",\"name\":\"x\",\"folders\":[\"$bh\"],\"skip\":[],\"target\":{\"kind\":\"folder\",\"path\":\"$bh/inside\"},\"when\":\"hand\",\"hour\":1,\"metered\":false,\"leave_out\":true,\"keep\":{\"daily\":7,\"weekly\":4,\"monthly\":12},\"weeks\":8,\"same\":false},\"keys\":{},\"password\":\"\"}")
fbsays "a target inside the source is refused" '.code == "inside"' "$r"

fbsays "forgetting needs the word" '.done == null' "$(post actions/backup/forget "{\"target\":\"$id\",\"params\":{}}")"
tok=$(post actions/backup/forget "{\"target\":\"$id\",\"params\":{},\"preview\":true}" | jq -r .token)
fbsays "with it the backup is forgotten" '.done == 1' "$(post actions/backup/forget "{\"target\":\"$id\",\"params\":{},\"token\":\"$tok\",\"confirm\":\"FORGET\"}")"
check "its password too" not jq -e --arg i "$id" '.[$i]' "/home/$user/.config/hearth/backup-keys.json"
check "what is stored stays" asuser env RESTIC_PASSWORD_FILE=/tmp/fb-folder.pw restic -r /srv/fb/one snapshots
pkill -f restic-rest-server; pkill -f 'sshd.*2222'
rm -rf /srv/fb "$bh" /tmp/fb-* "/home/$user/fb-sftp"
