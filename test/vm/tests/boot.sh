# Tabib's boot-level fixes on a real boot loader (Phase 9): a parameter that
# breaks the start fails once and the next start is as before; a good one is
# kept only after its check; undone, everything is as it was. It also starts
# the older kernel once. Runs over several starts; /var/lib/vm-test keeps
# where it is. Works with GRUB and with systemd-boot.
. ./lib.sh
T=/var/lib/vm-test; mkdir -p $T
stage=$(cat $T/stage 2>/dev/null || echo 1); fails=$(cat $T/fails 2>/dev/null || echo 0)
echo "=== start $stage: $(uname -r) $(cat /proc/cmdline)"
next() { echo $((stage + 1)) >$T/stage; echo "$fails" >$T/fails; date +%s >$T/when; touch /run/again; exit 0; }
fixd() { call -timeout 1000s fixd "$@"; }
sd() { ls /sys/firmware/efi/efivars/LoaderInfo-* >/dev/null 2>&1; } # set by systemd-boot
sd && echo "systemd-boot"
snap() {
	(cd / && find etc boot usr/lib/kernel -xdev \( -name 'initrd*' -o -name grubenv -o -name random-seed -o -path etc/ld.so.cache \) -prune -o \( -type f -exec sha256sum {} + -o -type l -printf 'link %p %l\n' -o -type d -printf 'dir %p %m %u %g\n' \) | sort)
	sd && find /boot/efi/loader/entries -type f -exec sha256sum {} + | sort
	return 0
}
same() { snap >/tmp/now; is "every file is as before" "$(diff $T/before /tmp/now | head -8)" ''; }
state() { jq -r '.fix // . | "\(.state) \(.error // "")"' <<<"$1" 2>/dev/null || echo "$1"; }
fix() { fixd ListFixes | jq -c ".fixes[]|select(.id==$1)"; }
has() { grep -qw -- "$1" /proc/cmdline && echo yes || echo no; }
apply() {
	local d; d=$(fixd DryRunRecipe "{\"id\":\"$1\"}")
	[ "$(jq -r .blocked <<<"$d" 2>/dev/null)" = "" ] || { echo "$d"; return; }
	fixd ApplyRecipe "{\"id\":\"$1\",\"plan\":\"$(jq -r .plan <<<"$d")\"}"
}
bad=initcall_blacklist=virtio_blk_init good=acpi_backlight=native
waiting() { if sd; then cat /sys/firmware/efi/efivars/LoaderEntryOneShot-* 2>/dev/null | tail -c +5 | tr -d '\0' | grep -c '^hearth-tabib-trial.conf$'; else grep -c '^next_entry=hearth-tabib-trial$' /boot/grub/grubenv; fi; }

case $stage in
1)
	install_hearth
	R=/etc/hearth/tabib/recipes
	for r in "t-bad $bad" "t-good $good"; do
		set -- $r
		printf '{"id":"%s","version":1,"title":"%s","match":{"distro":"'"$(. /etc/os-release; echo "$ID")"'"},"symptom":{"probe":"drivers","finding":"x"},"risk":"boot","takes":"reboot","steps":[{"kernel_param":{"param":"%s"}}],"verify_probe":"drivers","sources":["test"]}' "$1" "$1" "$2" >$R/$1.json; chmod 644 $R/$1.json
	done
	snap >$T/before
	echo "--- the password"
	is "refused without it" "$(apply t-good)" '*not_authorized*'
	is "and nothing changed" "$(waiting)" 0; same
	rm -f $T/before
	echo 'polkit.addRule(function(a, s) { if (a.id == "org.hearth.tabib.boot" && s.user == "owner") return polkit.Result.YES; });' >/etc/polkit-1/rules.d/00-test.rules
	sleep 2; snap >$T/before
	echo "--- a parameter that breaks the start"
	r=$(apply t-bad); is "on trial" "$(state "$r")" 'trial '
	is "chosen for one start" "$(waiting)" 1
	is "the kept file is not there yet" "$(ls /etc/default/grub.d/*tabib* /etc/kernel/install.d/*tabib* 2>/dev/null)" ''
	is "not checked before the start" "$(fixd VerifyFix '{"id":1}')" '*needs_reboot*'
	is "one trial at a time" "$(fixd DryRunRecipe '{"id":"t-good"}' | jq -r .blocked)" trial_pending
	next ;;
2)
	is "the start after is without it" "$(has $bad)" no
	took=$(($(date +%s) - $(cat $T/when))); is "a failed start came between ($took s)" "$([ $took -gt 45 ] && echo yes)" yes
	is "nothing is chosen any more" "$(waiting)" 0
	is "the fix says so" "$(state "$(fix 1)")" 'failed the machine started without*'
	same
	echo "--- one that works"
	r=$(apply t-good); is "on trial" "$(state "$r")" 'trial '
	next ;;
3)
	is "started with it" "$(has $good) $(has panic=30)" 'yes yes'
	is "still on trial" "$(fix 2 | jq -r '"\(.state) \(.rebooted)"')" 'trial true'
	r=$(fixd VerifyFix '{"id":2}'); is "checked, so kept" "$(state "$r")" 'verified '
	next ;;
4)
	is "the usual start has it, without the trial's own" "$(has $good) $(has panic=30)" 'yes no'
	is "still in place" "$(state "$(fix 2)")" 'verified '
	echo "--- the older kernel, once"
	old=$(ls /boot/vmlinuz-* | sed 's/.*vmlinuz-//' | grep -vx "$(uname -r)" | head -n 1); uname -r >$T/kernel; echo "$old" >$T/old
	is "chosen" "$(fixd StartKernelOnce "{\"kernel\":\"$old\"}" | jq -r .kernel)" "$old"
	is "not one that is gone" "$(fixd StartKernelOnce '{"kernel":"5.0-gone"}')" '*kernel_gone*'
	next ;;
5)
	is "it is running" "$(uname -r)" "$(cat $T/old)"
	next ;;
6)
	is "and only once" "$(uname -r)" "$(cat $T/kernel)"
	echo "--- undone from a terminal"
	hearth-tabib revert-all; is "it says so" "$?" 0
	same
	next ;;
7)
	is "the start has it no more" "$(has $good)" no
	same
	is "all in the audit log" "$(grep -c '"cmd":"ApplyRecipe"' /var/log/hearth/audit.log)" 3
	finish ;;
esac
