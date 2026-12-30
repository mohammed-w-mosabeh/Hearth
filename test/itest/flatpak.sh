# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# Permissions of Flatpak apps (docs/specs/plus.md C5, R11) with the real
# Flatpak, its sandbox and the real permission store: apps with each kind of
# right are described, a switch really stops an app from reading, undo brings
# back the exact file, and an update that adds a right raises an alert.
echo "== flatpak permissions (R11)"
apt-get install -y -qq --no-install-recommends /opt/flatpak-debs/*.deb >/dev/null 2>&1 || fail "the real flatpak is installed"
systemctl restart user@$uid.service # its D-Bus services and its session's folders are new
wait_until 30 systemctl is-active user@$uid.service || fail "user manager restarted"
asuser systemctl --user start hearthd.service || true
wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back"
key=$(api_key)
home=/home/$user
over=$home/.local/share/flatpak/overrides
fpw=/srv/flatpaks
rm -rf $fpw
mkdir -p $fpw/repo/{objects,tmp,extensions,state,refs/{heads,mirror,remotes}} $fpw/platform/usr/{bin,lib,etc,share} $fpw/platform/files
# Without OSTree's margin of 3% free space, which says nothing about Hearth
# and stops the test on a machine whose disk is nearly full.
printf '[core]\nrepo_version=1\nmode=archive-z2\nmin-free-space-percent=0\n' >$fpw/repo/config
# Docker hides parts of /proc, and then the kernel lets no sandbox have one
# of its own. A whole one, seen by the container only, makes up for that.
mkdir -p /run/itest-proc
mountpoint -q /run/itest-proc || mount -t proc proc /run/itest-proc
# It also limits the namespaces inside its own, through a file that Docker
# shows read-only.
mountpoint -q /proc/sys/user || mount --bind /run/itest-proc/sys/user /proc/sys/user

fsays() { # fsays "description" jq-filter json
	if jq -e "$2" >/dev/null 2>&1 <<<"$3"; then pass "$1"; else fail "$1: ${3:0:1500}"; fi
}
rights() { pkgs_api flatpak/rights; }
app_of() { rights | jq -c --arg a "user/org.itest.$1" '.apps[] | select(.id == $a)'; }
fp() { asuser env HOME=$home flatpak "$@"; }
fpact() { # fpact ACTION TARGET [PARAMS]: preview, then the action
	local tok
	tok=$(post "actions/flatperm/$1" "$(jq -nc --arg t "$2" --argjson p "${3:-{\}}" '{target:$t,params:$p,preview:true}')" | tee /tmp/fp.plan | jq -r '.token // empty')
	post "actions/flatperm/$1" "$(jq -nc --arg t "$2" --argjson p "${3:-{\}}" --arg k "$tok" '{target:$t,params:$p,token:$k}')"
}
fpset() { fpact set "user/org.itest.$1" "$(jq -nc --arg r "$2" --arg w "$3" '{right:$r,want:$w}')"; }

# The smallest runtime there can be: busybox.
cp /usr/bin/busybox $fpw/platform/usr/bin/
for b in sh cat ls sleep true; do ln -s busybox $fpw/platform/usr/bin/$b; done
# Flatpak makes a linker cache with it before the first start: ldconfig -X -C FILE.
# busybox needs none, so an empty one will do.
printf '#!/usr/bin/sh\n: >"$3"\n' >$fpw/platform/usr/bin/ldconfig
chmod 755 $fpw/platform/usr/bin/ldconfig
printf '[Runtime]\nname=org.itest.Platform\nruntime=org.itest.Platform/x86_64/1\nsdk=org.itest.Platform/x86_64/1\n' >$fpw/platform/metadata
fpapp() { # fpapp NAME: exports an app; stdin is the rest of its metadata
	local d=$fpw/$1
	rm -rf "$d"
	mkdir -p "$d/files/bin" "$d/export/share/applications"
	{ printf '[Application]\nname=org.itest.%s\nruntime=org.itest.Platform/x86_64/1\nsdk=org.itest.Platform/x86_64/1\ncommand=sh\n\n' "$1"; cat; } >"$d/metadata"
	printf '[Desktop Entry]\nType=Application\nName=%s <img src=x onerror=alert(1)>\nExec=sh\n' "$1" >"$d/export/share/applications/org.itest.$1.desktop"
	chown -R "$user:" $fpw
	fp build-export --disable-sandbox $fpw/repo "$d" stable >/tmp/fp.log 2>&1 || fail "export $1: $(tail -3 /tmp/fp.log)"
}
chown -R "$user:" $fpw
fp build-export --disable-sandbox --runtime $fpw/repo $fpw/platform 1 >/tmp/fp.log 2>&1 || fail "the runtime: $(tail -3 /tmp/fp.log)"
printf '[Context]\nshared=network;ipc;\nsockets=wayland;fallback-x11;\nfilesystems=xdg-download;\n' | fpapp Tame
printf '[Context]\nfilesystems=home;\nsockets=pulseaudio;\n' | fpapp Files
printf '[Context]\nfilesystems=home:ro;\n' | fpapp Reader
printf '[Context]\ndevices=all;\nsockets=x11;\n' | fpapp Devices
printf '[Session Bus Policy]\norg.freedesktop.Flatpak=talk\n' | fpapp Escape
printf '[Context]\nsockets=if:wayland:has-wayland;wayland;future-socket;\nfuture=thing;\n\n[Future Section]\na=b\n' | fpapp Future
fp remote-add --user --no-gpg-verify itest file://$fpw/repo >/tmp/fp.log 2>&1 || fail "the test remote: $(tail -3 /tmp/fp.log)"
for a in Tame Files Reader Devices Escape Future; do
	fp install --user -y --noninteractive itest org.itest.$a >/tmp/fp.log 2>&1 || fail "install $a: $(tail -3 /tmp/fp.log)"
done

all=$(rights)
echo "  $(jq -c '[.apps[] | [.app, .verdict, [.doors[].rule]]]' <<<"$all")"
fsays "each kind of app is judged right" '[.apps[] | {(.app): .verdict}] | add | . == {"org.itest.Tame":"well","org.itest.Files":"none","org.itest.Reader":"files","org.itest.Devices":"some","org.itest.Escape":"none","org.itest.Future":"well"}' "$all"
fsays "all devices is a side door to the camera and the microphone" '.apps[] | select(.app == "org.itest.Devices") | .reach.camera[0].rule == "all-devices" and .reach.microphone[0].rule == "all-devices" and ([.doors[].rule] | index("x11") != null)' "$all"
fsays "the sound connection is one to the microphone" '.apps[] | select(.app == "org.itest.Files") | [.reach.microphone[].rule] | index("sound") != null' "$all"
fsays "talking to Flatpak itself is a way out" '.apps[] | select(.app == "org.itest.Escape") | .doors[0].rule == "flatpak-bus" and .reach.files[0].rule == "outside"' "$all"
fsays "what this version does not know is shown and breaks nothing" '.apps[] | select(.app == "org.itest.Future") | [.rights[].id] | index("other:sockets=future-socket") != null' "$all"
fsays "the permission store answers" '.portal' "$all"

echo "secret-of-mine" >"$home/fp-secret"
chown "$user:" "$home/fp-secret"
reads() { fp run --user --command=cat org.itest.Files "$home/fp-secret" 2>&1; }
r=$(reads || true)
check "the test app can read a file of the user at first: ${r:0:300}" grep -qx secret-of-mine <<<"$r"
fsays "a switch is made without a password" '.done == 1' "$(fpset Files filesystems:home off)"
echo "  override: $(tr '\n' ' ' <"$over/org.itest.Files" 2>/dev/null)"
check "and Flatpak agrees" grep -q 'filesystems=.*!home' <<<"$(fp override --user --show org.itest.Files 2>&1)"
r=$(reads || true)
# cat itself has to say so: a sandbox that does not start proves nothing.
check "now the app really cannot read it: ${r: -200}" grep -q "^cat: .*fp-secret.*No such file" <<<"$r"
check "not a word of it" not grep -q secret-of-mine <<<"$r"
fsays "and it is judged anew" '.verdict == "well" and .changed' "$(app_of Files)"
id=$(rights | jq -r '.changes[0].id')
fsays "undo" '.done == 1' "$(fpact undo "$id")"
check "undo leaves no file where none was" test ! -e "$over/org.itest.Files"
check "and the app reads again" grep -qx secret-of-mine <<<"$(reads || true)"

# An override made with Flatpak's own command or Flatseal, and one by hand.
fp override --user --nosocket=pulseaudio --env=ITEST=1 org.itest.Files
printf '\n# by hand\n' >>"$over/org.itest.Files"
cp -a "$over/org.itest.Files" /tmp/fp.before
fsays "an override made elsewhere is shown as mine" '.changed and ([.rights[] | select(.id == "sockets:pulseaudio")][0] | .mode == "off" and .from == "me" and .own == "on")' "$(app_of Files)"
fsays "read only is a switch too" '.done == 1' "$(fpset Files filesystems:home ro)"
check "the rest of the file is kept" grep -q 'by hand' "$over/org.itest.Files"
check "with its variables" grep -q 'ITEST=1' "$over/org.itest.Files"
fsays "undo after an override made elsewhere" '.done == 1' "$(fpact undo "$(rights | jq -r '.changes[0].id')")"
check "undo brings back the exact file" cmp /tmp/fp.before "$over/org.itest.Files"
check "with its owner and mode" test "$(stat -c '%U %a' "$over/org.itest.Files")" = "$(stat -c '%U %a' /tmp/fp.before)"
fsays "back to the app's defaults" '.done == 1' "$(fpact reset user/org.itest.Files)"
fsays "asks first" '.risk == "destructive"' "$(cat /tmp/fp.plan)"
check "the override is gone" test ! -e "$over/org.itest.Files"
fsays "that can be undone as well" '.done == 1' "$(fpact undo "$(rights | jq -r '.changes[0].id')")"
check "to the exact file" cmp /tmp/fp.before "$over/org.itest.Files"
ln -sf /etc/passwd "$over/org.itest.Reader"
check "a link is never written through" grep -q '"error":"link"' <<<"$(fpset Reader filesystems:home off)"
rm -f "$over/org.itest.Reader"
fpset Tame filesystems:home rw >/dev/null
fsays "a way out of the sandbox is asked about" '.risk == "destructive" and .items[0].detail == "files-write"' "$(cat /tmp/fp.plan)"
for bad in filesystems:/etc 'other:sockets=future-socket' 'shared:x'; do
	check "refused: $bad" grep -q '"error":"no_right"' <<<"$(fpset Tame "$bad" rw)"
done
check "no other app can be named" grep -q '"error"' <<<"$(fpact set 'user/../../x' '{"right":"shared:network","want":"off"}')"

store() { asuser gdbus call --session --dest org.freedesktop.impl.portal.PermissionStore --object-path /org/freedesktop/impl/portal/PermissionStore --method "org.freedesktop.impl.portal.PermissionStore.$1" "${@:2}"; }
store SetPermission devices true camera org.itest.Tame "['yes']" >/dev/null || fail "the store takes an answer"
store SetPermission devices true camera org.itest.Reader "['yes']" >/dev/null
fsays "an answer from a dialog is shown as such" '[.rights[] | select(.id == "portal:camera")][0] | .from == "dialog" and .mode == "on"' "$(app_of Tame)"
fsays "and can be taken back" '.done == 1' "$(fpset Tame portal:camera off)"
check "in the store itself, for this app only: $(store Lookup devices camera)" grep -q "'org.itest.Reader': \['yes'\].*'org.itest.Tame': \['no'\]\|'org.itest.Tame': \['no'\].*'org.itest.Reader': \['yes'\]" <<<"$(store Lookup devices camera)"
fpact undo "$(rights | jq -r '.changes[0].id')" >/dev/null
check "and undone there" grep -q "'org.itest.Tame': \['yes'\]" <<<"$(store Lookup devices camera)"

asuser env HOME=$home setsid flatpak run --user --command=sleep org.itest.Tame 300 >/tmp/fp.run 2>&1 &
fprun() { app_of Tame | jq -e .running; }
for _ in $(seq 60); do fprun >/dev/null && break; sleep 1; done
if fprun >/dev/null; then pass "a running app is seen"; else
	fail "a running app is seen: $(rights | head -c 300) / $(tail -n 3 /tmp/fp.run) / $(tail -n +1 "/run/user/$uid/.flatpak"/*/pid 2>&1 | tr '\n' ' ')"
fi
fsays "and can be stopped to restart it" '.done == 1' "$(fpact stop user/org.itest.Tame)"
check "it is stopped" not fprun

rights >/dev/null # what the apps ask for before the update
printf '[Context]\nshared=network;ipc;\nsockets=wayland;fallback-x11;\nfilesystems=xdg-download;xdg-documents:ro;\ndevices=all;\n' | fpapp Tame
fp update --user -y --noninteractive org.itest.Tame >/tmp/fp.log 2>&1 || fail "the update: $(tail -3 /tmp/fp.log)"
t=$(app_of Tame)
fsays "an update that adds rights is noticed, with the difference" '[.gained[].id] | sort == ["devices:all","filesystems:xdg-documents"]' "$t"
fsays "and Home says so" '.items == [{"app":"user/org.itest.Tame","name":.items[0].name,"n":2}]' "$(pkgs_api flatpak/attention)"
fpact seen user/org.itest.Tame >/dev/null
fsays "until it was looked at" '.items == []' "$(pkgs_api flatpak/attention)"
check "nothing of a request is left behind" test -z "$(ls -A "$home/.local/share/hearth/flatperm" 2>/dev/null)"

for a in Tame Files Reader Devices Escape Future Platform; do fp uninstall --user -y --noninteractive org.itest.$a >/dev/null 2>&1 || true; done
fsays "apps that are gone are forgotten" '.apps == []' "$(rights)"
fp remote-delete --user --force itest >/dev/null 2>&1 || true
umount /run/itest-proc
rm -rf $fpw "${home:?}/fp-secret" "${home:?}/.local/share/flatpak" /tmp/fp.*
