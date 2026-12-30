# Backups of the user's files (docs/specs/plus.md C4, R9) on a machine with
# disks: layouts.sh bk, and USB=6G for run.sh. A USB disk with NTFS that is
# unplugged and plugged in again, the warning about the same disk for a
# partition, LUKS and a bind mount, and a power cut in the middle of a run.
. ./lib.sh
T=/root/vmt; mkdir -p $T
stage=$(cat $T/stage 2>/dev/null || echo 1); fails=$(cat $T/fails 2>/dev/null || echo 0)
echo "=== start $stage"
uid=$(id -u owner); port=7380; bh=/home/owner/bk
asowner() { runuser -u owner -- env XDG_RUNTIME_DIR=/run/user/$uid DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$uid/bus "$@"; }
login() {
	for _ in $(seq 120); do curl -fs "http://127.0.0.1:$port/api/v1/health" >/dev/null 2>&1 && break; sleep 1; done
	key=$(curl -s -o /dev/null -w '%{redirect_url}' "http://127.0.0.1:$port/auth?t=$(cat /home/owner/.config/hearth/token)" | sed 's/.*#k=//')
}
get() { curl -s -H "Authorization: Bearer $key" "http://127.0.0.1:$port/api/v1/$1"; }
post() { curl -s -m 300 -X POST -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:$port/api/v1/$1"; }
plan() { # plan NAME TARGET SAME WHEN
	jq -nc --arg n "$1" --arg h "$bh" --argjson t "$2" --argjson s "$3" --arg w "$4" '{plan:{id:"",name:$n,folders:[$h],skip:[],target:$t,when:$w,hour:0,metered:true,leave_out:true,keep:{daily:7,weekly:4,monthly:12},weeks:8,same:$s},keys:{},password:""}'
}
waitjob() { # waitjob DO ID
	for _ in $(seq 600); do
		[ "$(get backups | jq -r '.job.backup // "none"')" = none ] && { get "backups/ended/$1?backup=$2"; return; }
		sleep 0.5
	done
}
place() { # place NAME TARGET SAME: the ID and what the worker says of the place
	id=$(post backups "$(plan "$1" "$2" "$3" "${4:-hand}")" | jq -r '.id')
	post "backups/plans/$id/place" '' >/dev/null
	said=$(waitjob place "$id" | jq -c .answer)
}
ready() { # the rest of the setup of $id
	post "backups/plans/$id/init" '' >/dev/null
	is "it is made" "$(waitjob init "$id" | jq -r .answer.code)" ''
	pw=$(post "backups/plans/$id/kit" '' | jq -r .password); echo "$pw" >"$T/$id"
	post "backups/plans/$id/kit/saved" "$(jq -nc --arg t "$(tail -c 10 <<<"$pw")" '{tail:$t,where:"paper"}')" >/dev/null
}
last() { get backups | jq -c --arg i "$1" '.backups[] | select(.id == $i) | .runs[0] // {}'; }
settled() { # nothing at work for ten seconds, and the tests of $id were done where there are some
	quiet=0
	for _ in $(seq 900); do
		if get backups | jq -e --arg i "$id" '(.job | not) and (.backups[] | select(.id == $i) | (has("proven") | not) or .proven > 0)' >/dev/null; then quiet=$((quiet + 1)); else quiet=0; fi
		[ $quiet -ge 10 ] && break
		sleep 1
	done
}
usb() { echo "$1" >"/sys/bus/usb/devices/$(cat $T/usb)/authorized"; sleep 3; udevadm settle; }

case $stage in
1)
	install_hearth
	# A user who is logged in at the machine, as on a desktop: udisks asks
	# nobody then.
	mkdir -p /etc/systemd/system/getty@tty1.service.d
	printf '[Service]\nExecStart=\nExecStart=-/sbin/agetty --autologin owner --noclear %%I linux\n' >/etc/systemd/system/getty@tty1.service.d/auto.conf
	systemctl daemon-reload; loginctl enable-linger owner; systemctl restart getty@tty1
	for _ in $(seq 60); do loginctl list-sessions --no-legend | grep -q owner && break; sleep 1; done
	systemctl restart "user@$uid"; systemctl start udisks2; login
	is "a user is logged in" "$(loginctl list-sessions --no-legend | grep -c owner)" '[1-9]*'
	asowner mkdir -p $bh/Documents; asowner sh -c "echo hello >$bh/Documents/a; head -c 20000000 /dev/urandom >$bh/Documents/b"
	for d in /sys/bus/usb/devices/*; do [ -e "$d/authorized" ] && ls "$d":*/host* >/dev/null 2>&1 && basename "$d" >$T/usb; done
	dev=/dev/$(lsblk -dno NAME,TRAN | awk '$2 == "usb" {print $1}')
	echo 'type=7' | sfdisk -q "$dev"; udevadm settle; mkfs.ntfs -q -Q -L STICK "${dev}1" 2>&1 | tail -n 1
	mkfs.ext4 -q -L data /dev/vda2
	head -c 32 /dev/urandom >$T/luks; cryptsetup -q luksFormat --pbkdf pbkdf2 --pbkdf-force-iterations 1000 /dev/vda3 $T/luks; cryptsetup open --key-file $T/luks /dev/vda3 locked
	mkfs.ext4 -q -L locked /dev/mapper/locked; udevadm settle; udevadm trigger; udevadm settle
	mkdir -p /mnt/data /mnt/locked /mnt/bind; mount /dev/vda2 /mnt/data; mount /dev/mapper/locked /mnt/locked
	mkdir /home/owner/elsewhere; mount --bind /home/owner/elsewhere /mnt/bind; chown owner: /mnt/data /mnt/locked /home/owner/elsewhere

	echo "--- the same disk"
	for m in data locked bind; do
		place "$m" "{\"kind\":\"folder\",\"path\":\"/mnt/$m/backup\"}" false
		is "$m: it is on the disk of the files" "$(jq -c '[.place.same, .place.unknown]' <<<"$said")" '\[\["vda"\],false\]'
		post "backups/plans/$id/init" '' >/dev/null
		is "$m: nothing is made there without a yes" "$(waitjob init "$id" | jq -r .answer.code)" same
		[ ! -e "/mnt/$m/backup/config" ] && ok "$m: nothing is there" || bad "$m: a repository is there"
	done
	mkdir -p $bh/deep; mount --bind /mnt/data $bh/deep; chown owner: $bh/deep
	place inside '{"kind":"folder","path":"/mnt/data/other"}' true
	is "a place that a bind mount shows inside the files" "$(jq -r '.place.inside' <<<"$said")" true
	umount $bh/deep; rmdir $bh/deep
	place yes '{"kind":"folder","path":"/mnt/locked/yes"}' true; ready
	post actions/backup/run "{\"target\":\"$id\",\"params\":{}}" >/dev/null; waitjob run "$id" >/dev/null
	is "with a yes a run is stored there" "$(last "$id" | jq -r .result)" ok

	echo "--- a USB disk with NTFS"
	r=$(get backups/disks); echo "$r" | jq -c '[.[]|{label,fs,at,removable,model}]'
	is "it is offered" "$(jq -r '.[] | select(.label == "STICK") | "\(.fs) \(.removable)"' <<<"$r")" 'ntfs true'
	uuid=$(jq -r '.[] | select(.label == "STICK") | .uuid' <<<"$r"); echo "$uuid" >$T/uuid
	place stick "{\"kind\":\"disk\",\"uuid\":\"$uuid\",\"path\":\"hearth-backup\"}" false plugged; echo "$id" >$T/id
	is "it is another disk" "$(jq -c '[.code, .place.same, .place.unknown, .place.writable]' <<<"$said")" '\["",\[\],false,true\]'
	ready
	# The first run starts by itself, since the disk is there and the kit saved.
	for _ in $(seq 240); do [ "$(last "$id" | jq -r .result)" = ok ] && break; sleep 1; done
	r=$(last "$id"); is "the first run starts by itself and is stored" "$(jq -r '"\(.result)\(.code)"' <<<"$r")" ok
	settled # the tests of the new run follow by themselves and need the disk too
	is "the disk is let go of afterwards" "$(findmnt -no TARGET -S "UUID=$uuid")" ''
	usb 0
	is "unplugged: it waits for its disk" "$(get backups | jq -r --arg i "$id" '.backups[] | select(.id == $i) | "\(.waits) \(.trouble | length)"')" 'disk 0'
	post actions/backup/run "{\"target\":\"$id\",\"params\":{}}" >$T/said
	is "asked for now, it says why not" "$(cat $T/said)" '*disk*'
	# As if the last run was the day before: then plugging it in is the time.
	asowner systemctl --user stop hearthd
	db=/home/owner/.local/share/hearth/hearth.db
	asowner sqlite3 $db "update file_backup_runs set started = started - 90000000, data = json_set(data, '\$.started', json_extract(data, '\$.started') - 90000000, '\$.ended', json_extract(data, '\$.ended') - 90000000); update file_backups set kit_at = kit_at - 90000000 where kit_at > 0;"
	asowner systemctl --user start hearthd; login; sleep 5
	n=$(get backups | jq --arg i "$id" '[.backups[] | select(.id == $i) | .runs[] | select(.result == "ok")] | length')
	usb 1
	for _ in $(seq 180); do [ "$(get backups | jq --arg i "$id" '[.backups[] | select(.id == $i) | .runs[] | select(.result == "ok")] | length')" -gt "$n" ] && break; sleep 1; done
	is "plugged in again: a run starts by itself" "$(last "$id" | jq -r '"\(.result) \(.changed)"')" 'ok 0'

	settled
	echo "--- the power fails in the middle of a run"
	asowner sh -c "head -c 400000000 /dev/urandom >$bh/Documents/large"; sync
	post actions/backup/run "{\"target\":\"$id\",\"params\":{}}" >/dev/null
	for _ in $(seq 600); do get backups | jq -e '.job.progress.phase == "save" and .job.progress.bytes > 60000000' >/dev/null && break; sleep 0.1; done
	is "it is at work" "$(get backups | jq -r .job.progress.phase)" save
	echo 2 >$T/stage; echo "$fails" >$T/fails; sync $T/stage $T/fails
	echo b >/proc/sysrq-trigger; sleep 60
	;;
2)
	systemctl start udisks2; login; id=$(cat $T/id); pw=$(cat "$T/$id")
	for _ in $(seq 60); do [ "$(last "$id" | jq -r .result)" = failed ] && break; sleep 1; done
	is "the page says that it was cut off" "$(last "$id" | jq -r '"\(.result) \(.code)"')" 'failed cut'
	# NTFS was not closed: whether it opens is the driver's to say, not ours.
	# If it does not, the page says so, and the check of the disk is the user's.
	uuid=$(cat $T/uuid); post actions/backup/run "{\"target\":\"$id\",\"params\":{}}" >$T/said; cut -c1-300 $T/said
	if grep -q unopened $T/said; then
		ok "the disk needs a check first, and Hearth says so"
		ntfsfix "$(blkid -U "$uuid")" | tail -n 3
		post actions/backup/run "{\"target\":\"$id\",\"params\":{}}" >/dev/null
	fi
	waitjob run "$id" >/dev/null
	r=$(last "$id"); is "the next run stores all" "$(jq -r '"\(.result) \(.code)"' <<<"$r")" 'ok '
	# A lock that this disk lists and cannot remove keeps old runs longer, and
	# the page says why. It never stops a run.
	get backups | jq -c '{code: .job.answer.code, detail: .job.answer.detail}' | cut -c1-400
	[ "$(jq -r .result <<<"$r")" = ok ] || { jq -c . <<<"$r"; journalctl -b --no-pager -o cat -u udisks2 | tail -n 5; }
	mkdir -p /mnt/s; mount -o ro "UUID=$uuid" /mnt/s || mount -t ntfs-3g -o ro "UUID=$uuid" /mnt/s
	r=$(RESTIC_PASSWORD=$pw restic --no-cache --no-lock -r /mnt/s/hearth-backup check --read-data 2>&1); is "nothing that was stored is damaged" "$(tail -n 1 <<<"$r")" 'no errors were found'
	r=$(RESTIC_PASSWORD=$pw restic --no-cache --no-lock -r /mnt/s/hearth-backup restore latest --target /tmp/back 2>&1 | tail -n 1); echo "$r"
	is "and all of it comes back" "$(cd $bh && find . -type f -exec sha256sum {} + | sort)" "$(cd /tmp/back$bh && find . -type f -exec sha256sum {} + | sort)"
	umount /mnt/s
	# The other one is on LUKS, which nobody has opened after this start.
	yes=$(get backups | jq -r '.backups[] | select(.name == "yes") | .id')
	post actions/backup/run "{\"target\":\"$yes\",\"params\":{}}" >/dev/null; waitjob run "$yes" >/dev/null
	is "a folder whose disk is not mounted is no place to write to" "$(last "$yes" | jq -r '"\(.result) \(.code)"')" 'failed *'
	[ -z "$(ls -A /mnt/locked)" ] && ok "and nothing was written beside it" || bad "it wrote into the empty folder"
	finish
	;;
esac
