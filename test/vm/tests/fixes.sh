# Tabib's fix engine on a real system: every step type is applied and
# undone, and the system is compared, file by file, with what it was.
# Needs fixes-lib.sh beside it.
. ./fixes-lib.sh
echo "--- blocked"
d=$(fixd DryRunRecipe '{"id":"t-foreign"}'); is "a package of another source" "$(jq -r '.blocked + " " + .detail' <<<"$d")" 'package_foreign fw-foreign: Someone'
if [ "$distro" = ubuntu ]; then # Debian 13 has 0.5
	d=$(fixd DryRunRecipe '{"id":"t-audio"}'); is "sound settings need WirePlumber 0.5" "$(jq -r .blocked <<<"$d")" 'needs_newer'
	echo 'wireplumber.profiles = { }' >>/usr/share/wireplumber/wireplumber.conf # as 0.5 has it
fi

snap >/tmp/before
for n in udev hwdb quirk audio sysfs service package modprobe all; do
	echo "--- $n"
	SECONDS=0
	r=$(apply "t-$n"); is "applied" "$(state "$r")" '@(applied|verified)'
	case $n in
	udev) udevadm settle; is "udev knows the property" "$(udevadm info -q property /dev/input/event0 | grep HEARTH)" 'LIBINPUT_HEARTH_TEST=1' ;;
	hwdb) is "the database has the key" "$(systemd-hwdb query 'evdev:name:hearth-test-device:x' | grep KEYBOARD)" 'KEYBOARD_KEY_f8=brightnessup' ;;
	sysfs) is "the kernel took it" "$(cat /sys/power/mem_sleep)" '\[s2idle\] deep' ;;
	service) is "systemd reads it" "$(systemctl show -P RestartUSec systemd-logind.service)" '7s' ;;
	package) is "installed with what it needs" "$(dpkg-query -W -f '${db:Status-Abbrev}' fw-test fw-lib)" 'ii ii ' ;;
	modprobe) is "modprobe reads it" "$(modprobe -c | grep intertouch)" 'options psmouse synaptics_intertouch=1'
		is "the initramfs has it" "$(lsinitramfs "/boot/initrd.img-$(uname -r)" | grep -c hearth-tabib)" 1 ;;
	esac
	r=$(fixd Revert "{\"id\":$(id "$r")}"); is "undone" "$(state "$r")" 'reverted'
	snap >/tmp/after; is "every file, setting and package is as before" "$(diff /tmp/before /tmp/after | head -5)" ''
	[ $n = modprobe ] && is "the initramfs too" "$(lsinitramfs "/boot/initrd.img-$(uname -r)" | grep -c hearth-tabib)" 0
	echo "took ${SECONDS} s"
done
finish
