# Shared by fixes.sh and fixes-safety.sh (sourced): local package sources
# and one recipe per step type.
. ./lib.sh
distro=$(. /etc/os-release; echo "$ID") # ubuntu or debian
# A rebuild with every module takes minutes in emulation.
echo 'MODULES=dep' >/etc/initramfs-tools/conf.d/zz-test
echo 'COMPRESS=lz4' >>/etc/initramfs-tools/conf.d/zz-test
systemctl stop unattended-upgrades.service 2>/dev/null
install_hearth
fixd() { call -timeout 1000s fixd "$@"; }
R=/etc/hearth/tabib/recipes

echo "--- package sources"
pkg() { # NAME DEPENDS POSTINST: one small package in the current folder
	mkdir -p b/DEBIAN "b/usr/share/$1"; echo "$1" >"b/usr/share/$1/data"
	printf 'Package: %s\nVersion: 1.0\nArchitecture: all\nMaintainer: t <t@localhost>\nDescription: test\n%s' "$1" "${2:+Depends: $2
}" >b/DEBIAN/control
	[ -z "${3:-}" ] || { printf '#!/bin/sh\n%s\n' "$3" >b/DEBIAN/postinst; chmod 755 b/DEBIAN/postinst; }
	dpkg-deb -b b "$1.deb" >/dev/null; rm -rf b
}
repo() { # DIR ORIGIN: an index over DIR/*.deb
	(cd "$1" && mkdir -p dists/noble/main/binary-amd64 && for d in *.deb; do dpkg-deb -f "$d"; echo "Filename: $d"; echo "Size: $(stat -c %s "$d")"; echo "SHA256: $(sha256sum "$d" | cut -d' ' -f1)"; echo; done >dists/noble/main/binary-amd64/Packages
	p=main/binary-amd64/Packages
	printf 'Origin: %s\nLabel: %s\nSuite: noble\nCodename: noble\nArchitectures: amd64\nComponents: main\nSHA256:\n %s %s %s\n' "$2" "$2" "$(sha256sum "dists/noble/$p" | cut -d' ' -f1)" "$(stat -c %s "dists/noble/$p")" "$p" >dists/noble/Release)
	echo "deb [trusted=yes] file:$1 noble main" >>/etc/apt/sources.list.d/test.list
}
mkdir -p /srv/own /srv/other
(cd /srv/own; pkg fw-lib; pkg fw-test fw-lib; pkg fw-slow '' 'sleep 60'; pkg fw-user fw-test)
(cd /srv/other; pkg fw-foreign)
mv /etc/apt/sources.list /etc/apt/sources.list.off; rm -f /etc/apt/sources.list.d/*
repo /srv/own "${distro^}"; repo /srv/other Someone
apt-get update -qq 2>&1 | grep -v '^$' | head -5

echo "--- recipes"
recipe() { # ID TAKES STEPS
	printf '{"id":"%s","version":1,"title":"%s","match":{"distro":"'"$distro"'"},"symptom":{"probe":"drivers","finding":"x"},"risk":"system","takes":"%s","steps":[%s],"verify_probe":"drivers","sources":["test"]}' "$1" "$1" "$2" "$3" >"$R/$1.json"
	chmod 644 "$R/$1.json"
}
[ -e /sys/power/mem_sleep ] && echo "mem_sleep: $(cat /sys/power/mem_sleep)"
modprobe=$(printf '{"modprobe_option":{"module":"psmouse","options":"synaptics_intertouch=1"}}')
hwdb='{"hwdb_entry":{"match":"evdev:name:hearth-test-device:*","keys":{"f8":"brightnessup"}}}'
udev='{"udev_rule":{"match":{"SUBSYSTEM":"input","KERNEL":"event*"},"set":{"ENV{LIBINPUT_HEARTH_TEST}":"1"}}}'
quirk='{"libinput_quirk":{"match":{"MatchName":"*Touchpad*"},"set":{"AttrEventCode":"-BTN_RIGHT"}}}'
audio='{"audio_config":{"match":{"node.name":"~alsa_input.*"},"set":{"api.alsa.headroom":"1024"}}}'
sysfs='{"sysfs_setting":{"path":"/sys/power/mem_sleep","value":"s2idle"}}'
svc='{"service_dropin":{"unit":"systemd-logind.service","set":{"Service.RestartSec":"7"}}}'
recipe t-modprobe reboot "$modprobe"; recipe t-hwdb now "$hwdb"; recipe t-udev now "$udev"; recipe t-quirk login "$quirk"
recipe t-audio now "$audio"; recipe t-sysfs now "$sysfs"; recipe t-service now "$svc"
recipe t-package now '{"package_install":{"name":"fw-test"}}'; recipe t-slow now '{"package_install":{"name":"fw-slow"}}'
recipe t-foreign now '{"package_install":{"name":"fw-foreign"}}'
recipe t-all reboot "$hwdb,$udev,$quirk,$sysfs,$svc,{\"package_install\":{\"name\":\"fw-test\"}}"
echo '{"run":"id"}' >"$R/bad.json"; chmod 644 "$R/bad.json"
l=$(fixd ListRecipes); is "recipes are read, a bad one is refused" "$(jq -r '"\(.recipes|map(select(.id|startswith("t-")))|length) \(.bad|length)"' <<<"$l")" '11 1'
is "recipes for Debian are offered only there" "$(jq -r '[.recipes[]|select(.id=="firmware-iwlwifi")]|length' <<<"$l")" "$([ "$distro" = debian ] && echo 1 || echo 0)"

# Everything a step may touch, by content; and packages, by state.
snap() {
	(cd / && find etc usr/lib/udev usr/share boot -xdev \( -name 'initrd.img*' -o -path 'etc/ld.so.cache' \) -prune -o \( -type f -exec sha256sum {} + -o -type l -printf 'link %p %l\n' -o -type d -printf 'dir %p %m %u %g\n' \) | sort)
	dpkg-query -W -f '${Package} ${Version} ${db:Status-Abbrev}\n' | sort
	cat /sys/power/mem_sleep
}
state() { jq -r '.fix // . | "\(.state)\(if (.error // "") != "" then " " + (.error|tostring) else "" end)"' <<<"$1" 2>/dev/null || echo "$1"; }
apply() { # RECIPE: prints the fix's result
	local d; d=$(fixd DryRunRecipe "{\"id\":\"$1\"}")
	[ "$(jq -r .blocked <<<"$d" 2>/dev/null)" = "" ] || { echo "$d"; return; }
	fixd ApplyRecipe "{\"id\":\"$1\",\"plan\":\"$(jq -r .plan <<<"$d")\"}"
}
id() { jq -r '.fix.id' <<<"$1"; }
