# Full restore points (docs/specs/plus.md C3 level 2) on a reference machine
# (layouts.sh l1 to l4): the system is damaged three times and goes back from
# the page, from recovery mode and from the boot menu, the last time cut off in
# the middle. Needs DRIVER=full.py, which types at the console.
# Runs over several starts; /home/vmt, which no point holds, keeps where it is.
. ./lib.sh
T=/home/vmt; mkdir -p $T
stage=$(cat $T/stage 2>/dev/null || echo 1); fails=$(cat $T/fails 2>/dev/null || echo 0)
echo "=== start $stage: $(findmnt -no FSTYPE,OPTIONS / | tr -s ' ') $(cat /proc/cmdline)"
next() { echo $((stage + 1)) >$T/stage; echo "$fails" >$T/fails; echo "VMT-POINT $(cat $T/point 2>/dev/null)" >/dev/ttyS0; echo "VMT-NEXT $1" >/dev/ttyS0; sleep 1; touch /run/again; exit 0; }
uid=$(id -u owner); port=7380
asowner() { runuser -u owner -- env XDG_RUNTIME_DIR=/run/user/$uid DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$uid/bus "$@"; }
login() {
	for _ in $(seq 120); do curl -fs "http://127.0.0.1:$port/api/v1/health" >/dev/null 2>&1 && break; sleep 1; done
	key=$(curl -s -o /dev/null -w '%{redirect_url}' "http://127.0.0.1:$port/auth?t=$(cat /home/owner/.config/hearth/token)" | sed 's/.*#k=//')
}
get() { curl -s -H "Authorization: Bearer $key" "http://127.0.0.1:$port/api/v1/$1"; }
post() { curl -s -m 1500 -X POST -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:$port/api/v1/$1"; }
# state: what must be again as it was. The files that a start writes itself
# are not in it.
state() {
	dpkg-query -W -f '${Package}:${Architecture} ${Version} ${Status}\n'
	local top=(etc boot opt usr/bin usr/lib/systemd usr/lib/x86_64-linux-gnu usr/lib/modules)
	local not=(\( -path etc/resolv.conf -o -name grubenv -o -path etc/adjtime -o -path boot/efi -o -path etc/apparmor.d/cache \) -prune)
	(
		cd /
		find "${top[@]}" "${not[@]}" -o \( -type f -printf '%p %m %u %g %s\n' -o -type l -printf 'link %p %l\n' -o -type d -printf 'dir %p %m %u %g\n' \) 2>/dev/null
		find "${top[@]}" "${not[@]}" -o -type f -print0 2>/dev/null | xargs -0 -r sha256sum
	) | sort
}
same() {
	state >/tmp/now; is "packages and files are those of the point" "$(diff $T/want /tmp/now | head -12)" ''
	is "the package is as it was" "$(dpkg-query -W -f '${Version} ${Status}' vmt)" '1.0 install ok installed'
	is "its service runs" "$(systemctl is-active vmt)" active
	is "no unit failed" "$(systemctl --failed --no-legend --plain | awk '{print $1}' | tr '\n' ' ')" ''
	is "the start left nothing out" "$(journalctl -b --no-pager -o cat | grep -i 'ordering cycle' | head -3)" ''
	is "the user's file of afterwards is there" "$(cat /home/owner/afterwards)" "$stage"
	for _ in $(seq 60); do docker inspect -f '{{.State.Running}}' vmt 2>/dev/null | grep -q true && break; sleep 1; done
	is "the container runs" "$(docker inspect -f '{{.State.Running}}' vmt 2>&1)" true
	is "and has its data, of before and of afterwards" "$(docker exec vmt sh -c 'cat /data/before /data/after /inside' 2>&1 | tr '\n' ' ')" "before after$stage inside$stage "
	is "nothing is cut off, and no restart is needed" "$(get restore/full | jq -c '[.restoring, .restart]')" '\[null,false\]'
}
pkg() { # pkg VERSION
	local d=/tmp/pkg; rm -rf $d; mkdir -p $d/DEBIAN $d/usr/lib/systemd/system $d/etc $d/usr/share/vmt
	printf 'Package: vmt\nVersion: %s\nArchitecture: all\nMaintainer: t <t@example.org>\nDescription: test\n' "$1" >$d/DEBIAN/control
	echo /etc/vmt.conf >$d/DEBIAN/conffiles; echo "version $1" >$d/etc/vmt.conf; echo "$1" >$d/usr/share/vmt/v
	[ "$1" = 1.0 ] && echo old >$d/usr/share/vmt/only-old
	printf '[Service]\nExecStart=/bin/sleep infinity\n[Install]\nWantedBy=multi-user.target\n' >$d/usr/lib/systemd/system/vmt.service
	dpkg-deb -b $d /tmp/vmt.deb >/dev/null; dpkg --force-confnew -i /tmp/vmt.deb >/dev/null
}
damage() {
	echo $((stage + 1)) >/home/owner/afterwards
	docker exec vmt sh -c "echo after$((stage + 1)) >/data/after; echo inside$((stage + 1)) >/inside"
	pkg 2.0; echo 'changed by hand' >>/etc/vmt.conf; echo new >/etc/vmt-new; echo new >/usr/bin/vmt-new
	rm /usr/lib/systemd/system/vmt.service
	head -c 4096 /dev/urandom >"$(readlink -f /usr/lib/x86_64-linux-gnu/libnm.so.0)"
	echo 'UUID=11111111-2222-3333-4444-555555555555 /mnt ext4 defaults 0 2' >>/etc/fstab
	sync
}

case $stage in
1)
	install_hearth
	echo 'polkit.addRule(function(a, s) { if (a.id.indexOf("org.hearth.restore.") == 0 && s.user == "owner") return polkit.Result.YES; });' >/etc/polkit-1/rules.d/00-test.rules
	sed -i 's/^GRUB_TIMEOUT=.*/GRUB_TIMEOUT=15/' /etc/default/grub; update-grub >/dev/null 2>&1
	echo root:rescue-me | chpasswd
	pkg 1.0; systemctl daemon-reload; systemctl -q enable --now vmt
	systemctl start docker
	mkdir -p /tmp/img/bin /tmp/img/data; cp /bin/busybox /tmp/img/bin/; for a in sh cat sleep echo; do ln -s busybox /tmp/img/bin/$a; done
	tar -C /tmp/img -c . | docker import - vmt >/dev/null
	docker run -d --name vmt --restart always --network none -v vmtdata:/data vmt /bin/sleep 1000000 >/dev/null; docker exec vmt sh -c 'echo before >/data/before'
	loginctl enable-linger owner; systemctl restart "user@$uid"; login
	echo "--- the check"
	r=$(post restore/full/ready '{"place":"","binds":{}}'); echo "$r" | jq -c '{provider,why,missing,place,first,later,after,fits,risks,left,docker,places:[.places[]|{at,free,root}],parts:[.parts[]|{path,bind,include,size}]}' || echo "$r"
	is "it can be done" "$(jq -r '"\(.missing)\(.fits)"' <<<"$r")" true
	case $(findmnt -no FSTYPE /) in btrfs) want=snapper ;; *) want=copy ;; esac
	is "the way" "$(jq -r .provider <<<"$r")" $want
	binds=$(jq -r '[.parts[]|select(.bind)|(if .include then "+" else "-" end)+.path]|join("\n")' <<<"$r")
	if [ -d /home/system/opt ]; then
		is "both bind mounts are found" "$(jq -r '[.parts[]|select(.bind)|.path]|sort|join(" ")' <<<"$r")" 'opt var/lib/flatpak'
		is "the points go to the large disk" "$(jq -r '.places[0].root' <<<"$r")" false
	fi
	echo "--- the setup"
	b=$(jq -nc --arg p "$(jq -r .place <<<"$r")" --arg b "$binds" '{target:"full",params:{on:"true",auto:"true",keep:"5",place:$p,binds:$b}}')
	r=$(post actions/restore/full-setup "$b"); is "it is set up" "$(jq -r .done <<<"$r" 2>/dev/null || echo "$r")" 1; [ "$(jq -r .done <<<"$r")" = 1 ] || { echo "$r"; journalctl --no-pager -o cat -n 40; finish; }
	is "the boot menu has the entry" "$(grep -c 'hearth-rescue' /boot/grub/grub.cfg | sed 's/^[1-9].*/yes/')" yes
	free=$(stat -f -c '%a * %S' /); free=$((free))
	state >$T/want
	echo "--- a point"
	t=$(date +%s); r=$(post actions/restore/full-create '{"target":"full","params":{}}'); echo "  took $(($(date +%s) - t)) s: $r"
	get restore/full | jq -c '.points[]|{id,provider,packages,kernel,files,bytes,written}'
	get restore/full | jq -r '.points[0].id' >$T/point
	is "there is a point" "$(cat $T/point)" '20*Z-*'
	[ -s $T/point ] || { journalctl --no-pager -o cat -n 40; finish; }
	if [ -d /home/system/opt ]; then
		now=$(stat -f -c '%a * %S' /); used=$(((free - now) >> 20)); is "root did not fill up ($used MB)" "$([ $used -lt 60 ] && echo yes)" yes
	fi
	echo "--- damaged, and back from the page"
	damage
	p=$(post "restore/full/points/$(cat $T/point)/preview" '{}'); echo "$p" | jq -c '{blocked,detail,write,delete,bytes,kernel,packages,config:[.config[].path],folders}' || echo "$p"
	is "the preview names the package" "$(jq -c '[.packages[]|[.name,.now,.then]]' <<<"$p")" '*"2.0","1.0"*'
	b=$(jq -nc --arg t "$(cat $T/point)" --arg h "$(jq -r .hash <<<"$p")" '{target:$t,params:{hash:$h}}')
	tok=$(post actions/restore/full-rollback "$(jq -c '. + {preview:true}' <<<"$b")" | jq -r .token)
	is "not without the word" "$(post actions/restore/full-rollback "$(jq -c --arg t "$tok" '. + {token:$t}' <<<"$b")")" '*confirm*'
	tok=$(post actions/restore/full-rollback "$(jq -c '. + {preview:true}' <<<"$b")" | jq -r .token)
	t=$(date +%s); r=$(post actions/restore/full-rollback "$(jq -c --arg t "$tok" '. + {token:$t,confirm:"RESTORE"}' <<<"$b")"); echo "  took $(($(date +%s) - t)) s: $r"
	is "it went back" "$(jq -r '"\(.done > 0) \(.failed | length)"' <<<"$r" 2>/dev/null)" 'true 0'
	is "and asks for a restart" "$(get restore/full | jq -r .restart)" true
	next normal ;;
2)
	login; same
	is "a light point was made first" "$(get restore | jq -r '.points[0].trigger')" rollback
	echo "--- damaged; next is recovery mode"
	damage; next recovery ;;
3)
	login; same
	echo "--- damaged so that nothing starts; next is the boot menu's entry"
	damage
	# Not hearth-rescue: it is what starts next.
	find /usr/share /usr/lib/modules /usr/bin -xdev -type f -size +300k ! -name hearth-rescue >/run/large
	is "a large part is to be written" "$(wc -l </run/large | sed 's/^[0-9]\{3,\}$/many/')" many
	cp /bin/busybox /tmp/busybox; /tmp/busybox true # it needs no library, and its own file stays whole; /run lets nothing run
	echo "VMT-POINT $(cat $T/point)" >/dev/ttyS0; echo "VMT-NEXT rescue" >/dev/ttyS0
	echo 4 >$T/stage; echo "$fails" >$T/fails; sync; sleep 1
	echo 1 >/proc/sys/kernel/panic # systemd can stumble over the damage before the end of this
	# The shell itself is among them, and the C library comes last: from here on
	# no program starts.
	exec /tmp/busybox sh -c 'b=/tmp/busybox
		while read -r f; do $b truncate -s 1000 "$f"; done </run/large
		$b head -c 4096 /dev/zero >/usr/lib/x86_64-linux-gnu/libc.so.6; $b sync; echo "rc=0"; $b sleep 1; echo b >/proc/sysrq-trigger' ;;
4)
	login; same
	is "the cut one was finished from the boot menu" "$(get restore/full | jq -r .restored.point)" "$(cat $T/point)"
	echo "--- turned off"
	b='{"target":"full","params":{"on":"false","auto":"false","keep":"5","place":"","binds":""}}'
	had=$(get restore/full | jq -r ".points[].id" | paste -sd " ")
	post actions/restore/full-setup "$b"; echo
	is "the entry goes" "$(grep -c hearth-rescue /boot/grub/grub.cfg)" 0
	# On Btrfs also what each restore replaced: that stays for seven days.
	is "the points stay" "$(get restore/full | jq -r ".points[].id" | paste -sd " ")" "$had"
	is "the one gone back to is among them" "$(tr " " "\n" <<<"$had" | grep -cxF "$(cat $T/point)")" 1
	finish ;;
esac
