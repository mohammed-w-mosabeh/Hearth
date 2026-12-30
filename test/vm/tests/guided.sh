# Tabib's guided probes in hearth-fixd's real sandbox: a real sleep, a
# virtual camera (vivid), virtual keys and a virtual touchpad (uinput).
. ./lib.sh
install_hearth
probe() { call -timeout 100s fixd RunProbe "{\"probe\":\"$1\"}"; }

is "the helper answers a group member" "$(call fixd Ping | jq -r .helper)" 'fixd'
is "and nobody else" "$(setpriv --reuid=nobody --regid=nogroup --clear-groups hearth-helperctl fixd Ping 2>&1)" '*not_permitted*'

echo "--- camera"
is "no camera" "$(probe camera_frame | codes)" '*: camera_missing'
modprobe vivid n_devs=1 node_types=0x1 && sleep 2
# Device rules are read when the unit starts, and the camera is new.
systemctl kill hearth-fixd.service; sleep 1
r=$(probe camera_frame); is "a picture" "$(codes <<<"$r")" 'needs_user: camera_picture'
jq -c '.evidence.items' <<<"$r"
jq -r .image <<<"$r" | base64 -d >/tmp/p.jpg
is "it is a JPEG" "$(head -c 3 /tmp/p.jpg | od -An -tx1)" ' ff d8 ff'

echo "--- keys and touchpad"
python3 ./uinput.py & up=$!
for _ in $(seq 60); do [ -e /run/uinput.ready ] && break; sleep 1; done
press() { # once the helper has the devices open
	for _ in $(seq 60); do
		ls -l "/proc/$(systemctl show -P MainPID hearth-fixd.service)/fd" 2>/dev/null | grep -q /dev/input/ && break
		sleep 0.5
	done
	sleep 1; echo "$1" >/run/uinput.do
}
press keys & is "both brightness keys arrive" "$(probe brightness_keys | codes)" 'fail: keys_no_effect'
press other & r=$(probe brightness_keys); is "other keys say nothing" "$(codes <<<"$r")" 'fail: keys_silent'
press touch & r=$(probe touchpad_use); is "the touchpad works" "$(codes <<<"$r")" 'pass: touchpad_works'
jq -c '.evidence.items' <<<"$r"
kill $up

echo "--- sandbox"
pid=$(systemctl show -P MainPID hearth-fixd.service)
is "capabilities: wake alarm only" "$(grep CapBnd /proc/$pid/status | cut -f2)" '0000000800000000'
is "no devices but input and cameras" "$(systemctl show -P DeviceAllow hearth-fixd.service | sort | tr '\n' ' ')" '*char-input r*char-video4linux rw*'

echo "--- sleep"
cat /sys/power/mem_sleep
r=$(probe sleep); is "it slept and woke" "$(codes <<<"$r")" '*: sleep_ok*'
jq -c '.evidence' <<<"$r"
# As an ordinary user: logind lets a caller pass its own inhibitors. There
# is no session here, so polkit has to be told that owner may.
mkdir -p /etc/polkit-1/rules.d
echo 'polkit.addRule(function(a, s) { if (a.id == "org.freedesktop.login1.inhibit-block-sleep" && s.user == "owner") return "yes"; });' >/etc/polkit-1/rules.d/00-test.rules
sleep 2
block() { exec setpriv --reuid=owner --regid=owner --init-groups systemd-inhibit --what=sleep --mode=block --who=test sleep 300; }
block & b=$!
for _ in $(seq 60); do
	systemd-inhibit --list --no-pager | grep -q "owner.*sleep" && break
	sleep 1
	kill -0 $b 2>/dev/null || { block & b=$!; } # refused while the last sleep is still ending
done
is "it is registered" "$(systemd-inhibit --list --no-pager | grep -c "owner.*sleep")" 1
is "a program that keeps it awake is respected" "$(probe sleep | codes)" 'partial: sleep_inhibited'
is "refused calls are audited too" "$(grep -c RunProbe /var/log/hearth/audit.log)" '[1-9]*'
echo "--- idle exit"
for _ in $(seq 100); do [ "$(systemctl is-active hearth-fixd.service)" = active ] || break; sleep 1; done
is "the helper leaves when idle" "$(systemctl is-active hearth-fixd.service)" 'inactive'
finish
