# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# Light restore points (docs/specs/plus.md C3, R7): an update that breaks a
# service is noticed, named and rolled back, with the real apt, dpkg, systemd
# and polkit, from signed sources made here.
echo "== restore points (R7)"
usermod -aG hearth "$user"
systemctl restart user@$uid.service
wait_until 30 systemctl is-active user@$uid.service || fail "user manager restarted"
asuser systemctl --user start hearthd.service || true
wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back"
key=$(api_key)
rp=/srv/points
store=/var/lib/hearth/points
# Points never use the last 15% of a disk, and the host's may be fuller.
mountpoint -q $store || { mkdir -p $store; mount -t tmpfs -o size=2g,mode=700 tmpfs $store; }
systemctl stop hearth-broker.service # it sees mounts from when it started
rm -rf $rp
mkdir -p $rp/{www/main/pool,arch/pool,key,old}
export GNUPGHOME=$rp/key
chmod 700 $GNUPGHOME
gpg --batch --quiet --passphrase '' --quick-gen-key 'itest <itest@example.invalid>' ed25519 sign never 2>/dev/null
gpg --export >/usr/share/keyrings/itest-points.gpg

rpdeb() { # rpdeb DIR NAME VERSION [control line]...: packs $rp/b, which the caller filled
	local dir=$1 name=$2 version=$3
	shift 3
	mkdir -p $rp/b/DEBIAN "$rp/b/usr/share/$name"
	echo "$name $version" >"$rp/b/usr/share/$name/version"
	{
		printf 'Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: itest <itest@example.invalid>\nInstalled-Size: 10\n' "$name" "$version"
		[ $# = 0 ] || printf '%s\n' "$@"
		printf 'Description: test package %s\n' "$name"
	} >$rp/b/DEBIAN/control
	dpkg-deb --root-owner-group --build $rp/b "$dir/${name}_${version}_all.deb" >/dev/null
	rm -rf $rp/b
}
rpsvc() { # rpsvc DIR VERSION: a service with a settings file; 2.0 cannot start
	mkdir -p $rp/b/{DEBIAN,etc,usr/lib/systemd/system}
	echo "level = $2" >$rp/b/etc/rp-svc.conf
	echo /etc/rp-svc.conf >$rp/b/DEBIAN/conffiles
	local run="/usr/bin/python3 -m http.server --bind 127.0.0.1 --directory /usr/share/rp-svc 8210"
	[ "$2" = 1.0 ] || run="/bin/sh -c 'echo DB_PASSWORD=hunter2; echo \"<img src=x onerror=alert(1)> cannot read level\"; exit 1'"
	printf '[Service]\nExecStart=%s\n[Install]\nWantedBy=multi-user.target\n' "$run" >$rp/b/usr/lib/systemd/system/rp-svc.service
	printf '#!/bin/sh\nsystemctl daemon-reload\nsystemctl restart --no-block rp-svc.service\n' >$rp/b/DEBIAN/postinst
	chmod 755 $rp/b/DEBIAN/postinst
	if [ "$2" = 1.0 ]; then rpdeb "$1" rp-svc 1.0; else rpdeb "$1" rp-svc "$2" 'Depends: rp-added'; fi
}
rpindex() { # rpindex DIR
	mkdir -p "$1/dists/trixie/main/binary-amd64"
	(
		cd "$1"
		apt-ftparchive packages pool >dists/trixie/main/binary-amd64/Packages
		cd dists/trixie
		rm -f InRelease
		apt-ftparchive -o APT::FTPArchive::Release::Origin=Itest -o APT::FTPArchive::Release::Label=Itest -o APT::FTPArchive::Release::Suite=trixie \
			-o APT::FTPArchive::Release::Codename=trixie -o APT::FTPArchive::Release::Architectures=amd64 -o APT::FTPArchive::Release::Components=main release . >$rp/Release
		gpg --batch --quiet --clearsign --output InRelease $rp/Release
	)
}
rpsvc $rp/old 1.0
rpdeb $rp/old rp-old 1.0   # only the archive of a past day still has it
rpdeb $rp/old rp-gone 1.0  # nobody has it
rpdeb $rp/old rp-core 1.0 'Source: glibc'
rpdeb $rp/old rp-data 1.0 'Source: postgresql-17'
cp $rp/old/rp-svc_1.0_all.deb $rp/www/main/pool/
cp $rp/old/rp-old_1.0_all.deb $rp/arch/pool/
rpsvc $rp/www/main/pool 2.0
rpdeb $rp/www/main/pool rp-added 1.0
for p in old gone; do rpdeb $rp/www/main/pool rp-$p 2.0; done
rpdeb $rp/www/main/pool rp-core 2.0 'Source: glibc'
rpdeb $rp/www/main/pool rp-data 2.0 'Source: postgresql-17'
rpindex $rp/www/main
rpindex $rp/arch
unset GNUPGHOME

mkdir -p /root/sources.away
mv /etc/apt/sources.list.d/* /root/sources.away/ 2>/dev/null || true
[ ! -s /etc/apt/sources.list ] || mv /etc/apt/sources.list /root/sources.away/
printf 'Types: deb\nURIs: http://127.0.0.1:8199/main\nSuites: trixie\nComponents: main\nSigned-By: /usr/share/keyrings/itest-points.gpg\n' >/etc/apt/sources.list.d/itest-points.sources
printf 'Acquire::Snapshots::URI::Override::Label::Itest "http://127.0.0.1:8199/snap/@SNAPSHOTID@/";\n' >/etc/apt/apt.conf.d/99itest-points
dpkg -i $rp/old/*.deb >/dev/null 2>&1 || fail "the old versions are installed"
echo "# mine" >>/etc/rp-svc.conf # a change of the user's, which every step must keep
touch -d 2026-01-02T03:04:05Z /var/lib/dpkg/info/rp-old.list
touch -d 2026-02-03T03:04:05Z /var/lib/dpkg/info/rp-gone.list
mkdir -p $rp/www/snap
ln -s ../../arch $rp/www/snap/20260102T030405Z
chmod -R a+rX $rp/www $rp/arch $rp
chmod 700 $rp/key
systemd-run --quiet --unit=itest-points.service /usr/bin/python3 -m http.server --bind 127.0.0.1 --directory $rp/www 8199
wait_until 10 port_open 8199 || fail "the test sources are served"
apt-get update -qq || fail "apt reads the test sources"
wait_until 10 port_open 8210 || fail "the service of the old version listens"
rprules=/etc/polkit-1/rules.d/56-hearth-itest-points.rules
rpallow() { # rpallow ACTION...
	local l
	l=$(printf '"%s",' "$@")
	printf 'polkit.addRule(function(action, subject) {\n\tvar ok = [%s];\n\tif (ok.indexOf(action.id) >= 0 && subject.user == "tester") {\n\t\treturn polkit.Result.YES;\n\t}\n});\n' "$l" >$rprules
	sleep 1 # polkitd reloads rules on change
}
rpallow org.freedesktop.packagekit.system-update

rsays() { # rsays "description" jq-filter json
	if jq -e "$2" >/dev/null 2>&1 <<<"$3"; then pass "$1"; else fail "$1: ${3:0:900}"; fi
}
points() { pkgs_api restore; }
newest() { points | jq -r '.points[0].id // empty'; }
point() { pkgs_api "restore/points/$1"; }
looked() { point "$1" | jq -e '.after != null' >/dev/null; }
rollback() { # rollback POINT INCLUDE: preview, then the action
	local p h tok
	p=$(post "restore/points/$1/preview" "{\"include\":$(jq -Rc 'split(",") | map(select(. != ""))' <<<"$2")}")
	h=$(jq -r .hash <<<"$p")
	tok=$(post actions/restore/rollback "{\"target\":\"$1\",\"params\":{\"hash\":\"$h\",\"include\":\"$2\"},\"preview\":true}" | jq -r '.token // empty')
	post actions/restore/rollback "{\"target\":\"$1\",\"params\":{\"hash\":\"$h\",\"include\":\"$2\"},\"token\":\"$tok\"}"
}
v() { dpkg-query -W -f '${Version}' "$1" 2>/dev/null; }

rsays "no point and no consent at first" '.points == [] and .settings.hook == false and .settings.keep == 20' "$(points)"
r=$(post restore/points '{"op":"update-all","target":"all","download":"ask"}')
rsays "a point asks before it fetches the lists of a past day" '.need == null and .saved == 5 and .not == 0' "$r"
id=$(jq -r '.id' <<<"$r")
p=$(point "$id")
echo "  saved from: $(jq -c '[.changes[] | {(.name): .file.from}] | add' <<<"$p")"
rsays "each version came from where it could" '([.changes[] | {(.name): .file.from}] | add) as $f | $f["rp-svc"] == "source" and $f["rp-old"] == "snapshot" and $f["rp-gone"] == "files"' "$p"
rsays "the state before is in it" '(.state.active | index("rp-svc.service")) and ([.state.ports[] | select(.port == 8210 and .unit == "rp-svc.service")] | length) == 1 and .state.kernel != "" and .count > 50' "$p"
rsays "and the config history from before" '.snapshot | test("^[0-9]{8}T[0-9]{6}\\.[0-9]{3}$")' "$p"
check "the store is root's alone" test "$(stat -c '%U %a' $store $store/debs | sort -u)" = "root 700"
check "no saved file can be read by others" test -z "$(find $store -type f -perm /077)"
packed=$(jq -r '.changes[] | select(.name == "rp-gone") | .file.sha' <<<"$p")
check "dpkg can read a package that was packed again" test "$(dpkg-deb -f "$store/debs/$packed.deb" Version)" = 1.0

r=$(post actions/package/download '{"target":"all"}')
r=$(post actions/package/update-all "{\"target\":\"all\",\"token\":\"$(post actions/package/update-all '{"target":"all","preview":true}' | jq -r '.token')\"}")
rsays "the update went through" '(.failed | length) == 0 and .done > 0' "$r"
check "the new version is in place" test "$(v rp-svc)" = 2.0
check "the system is looked at by itself" wait_until 90 looked "$id"
p=$(point "$id")
rsays "the service that broke is named, once" '.after.health.ok == false and [.after.health.trouble[] | select(.unit == "rp-svc.service")] == [.after.health.trouble[] | select(.kind == "failed")] and (.after.health.trouble | length) == 1' "$p"
rsays "with the lines of its log, secrets masked" '.after.health.trouble[0].lines | (join("\n") | contains("cannot read level")) and (join("\n") | contains("hunter2") | not)' "$p"
rsays "what was added is recorded" '.changes[] | select(.name == "rp-added") | .new == "1.0" and .old == null' "$p"
wait_until 45 bash -c "curl -s -H 'Authorization: Bearer $key' http://127.0.0.1:$port/api/v1/restore/attention | grep -q rp-svc"
rsays "Home hears of it" '.point == "'"$id"'" and .trouble[0].unit == "rp-svc.service"' "$(pkgs_api restore/attention)"
check "nothing was rolled back by itself" test "$(v rp-svc)" = 2.0

plan=$(post "restore/points/$id/preview" '{"include":[]}')
rsays "a forbidden package stays, with its reason" '.stay[] | select(.name == "rp-core") | .why == "core"' "$plan"
rsays "so does a database, unless it is chosen" '.stay[] | select(.name == "rp-data") | .why == "data"' "$plan"
rsays "the rest goes back and what was added goes" '([.back[].name] | sort) == ["rp-gone", "rp-old", "rp-svc"] and [.remove[].name] == ["rp-added"] and .blocked == []' "$plan"
rsays "choosing the core package changes nothing" '(.stay[] | select(.name == "rp-core") | .why == "core") and (.back | length) == 3' "$(post "restore/points/$id/preview" '{"include":["rp-core:all"]}')"
rsays "without the administrator nothing goes back" '(.done // 0) == 0' "$(rollback "$id" "")"
check "and nothing changed" test "$(v rp-svc)" = 2.0
rpallow org.freedesktop.packagekit.system-update org.hearth.restore.rollback org.hearth.restore.manage

# A saved file that was changed on the disk is refused.
sha=$(jq -r '.changes[] | select(.name == "rp-old") | .file.sha' <<<"$p")
cp $store/debs/"$sha".deb /root/good.deb
printf x >>$store/debs/"$sha".deb
rsays "a package file changed after it was saved is refused" '.stay[] | select(.name == "rp-old") | .why == "altered"' "$(post "restore/points/$id/preview" '{"include":[]}')"
cat /root/good.deb >$store/debs/"$sha".deb
check "a plan from before is not carried out" call_says '"error":"changed"' restore.rollback "{\"point\":\"$id\",\"include\":[],\"hash\":\"$(printf '0%.0s' $(seq 64))\"}"
check "nothing changed by that" test "$(v rp-svc)" = 2.0

r=$(rollback "$id" "")
rsays "the rollback did what was shown" '.done == 4 and (.failed | length) == 0' "$r"
check "the exact old versions are back" test "$(v rp-svc) $(v rp-old) $(v rp-gone)" = "1.0 1.0 1.0"
check "what the update added is gone" not v rp-added
check "the core package and the database stayed" test "$(v rp-core) $(v rp-data)" = "2.0 2.0"
check "the service runs again" wait_until 15 port_open 8210
check "the settings file is the user's own" test "$(cat /etc/rp-svc.conf)" = "level = 1.0
# mine"
check "dpkg has nothing to complain about" test -z "$(dpkg --audit)"
back=$(newest)
rsays "the state before the rollback is a point too" '.trigger == "rollback" and ([.changes[] | select(.name == "rp-svc" and .old == "2.0" and .file != null)] | length) == 1' "$(point "$back")"
check "the system is looked at again" wait_until 90 looked "$back"
rsays "and is healthy" '.after.health.ok' "$(point "$back")"
points >/dev/null
rsays "Home is quiet again" '.point == null' "$(pkgs_api restore/attention)"
rsays "the database goes back when it is chosen" '.done == 1' "$(rollback "$id" "rp-data:all")"
check "to its old version" test "$(v rp-data)" = 1.0
wait_until 90 looked "$(newest)" || true

echo "  -- apt in a terminal"
apt_update() { timeout 120 apt-get install -y -qq rp-old=2.0 >/tmp/apt.out 2>&1; }
apt_back() { dpkg -i $rp/old/rp-old_1.0_all.deb >/dev/null 2>&1; }
n=$(points | jq '.points | length')
apt_update
check "without consent apt makes no point" test "$(points | jq '.points | length')" = "$n"
apt_back
rsays "consent is given on the page" '.done == 1' "$(post actions/restore/setup '{"target":"light","params":{"hook":"true","keep":"20"}}')"
t0=$(date +%s%N)
check "an update with plain apt works" apt_update
echo "  it took $((($(date +%s%N) - t0) / 1000000)) ms with the hook"
hooked=$(newest)
rsays "and got a point, from what is on the disk" '.trigger == "hook" and .changes[0].name == "rp-old" and .changes[0].old == "1.0" and .changes[0].file != null' "$(point "$hooked")"
check "with a look afterwards" wait_until 90 looked "$hooked"
rsays "that says what is new" '.changes[0].new == "2.0" and .after.health.ok' "$(point "$hooked")"

hook_case() { # hook_case "description" seconds: apt must work and be done in time
	apt_back
	t0=$(date +%s)
	if apt_update && [ "$(v rp-old)" = 2.0 ] && [ $(($(date +%s) - t0)) -le "$2" ]; then pass "$1"; else
		fail "$1 ($(($(date +%s) - t0)) s)"
		tail -5 /tmp/apt.out
	fi
}
as_broker() { # as_broker SCRIPT: stands in for the broker while the hook runs
	printf '#!/bin/sh\n[ "$1" = point-hook ] || exec /usr/local/lib/hearth-broker.real "$@"\n%s\n' "$1" >/root/fake-broker
	chmod 755 /root/fake-broker
	mount --bind /root/fake-broker /usr/bin/hearth-broker
}
cp /usr/bin/hearth-broker /usr/local/lib/hearth-broker.real # for all but the hook
as_broker 'kill -SEGV $$'
hook_case "a hook that crashes does not stop apt" 15
umount /usr/bin/hearth-broker
as_broker 'trap "" TERM; exec sleep 300'
hook_case "a hook that hangs ends after 20 seconds" 30
umount /usr/bin/hearth-broker
as_broker 'head -c 10 >/dev/null; exit 3'
hook_case "a hook that reads only a little does not stop apt" 15
umount /usr/bin/hearth-broker
mount -t tmpfs -o size=64k,mode=0700 tmpfs $store
touch $store/hook
head -c 1M /dev/zero >$store/full 2>/dev/null || true
hook_case "a full disk does not stop apt" 30
umount $store
mv /usr/lib/hearth/apt-hook /usr/lib/hearth/apt-hook.away
hook_case "a hook that is gone does not stop apt" 15
mv /usr/lib/hearth/apt-hook.away /usr/lib/hearth/apt-hook
python3 -c 'import fcntl, time; f = open("/var/lib/hearth/points/lock", "w"); fcntl.flock(f, fcntl.LOCK_EX); print("held", flush=True); time.sleep(20)' >/tmp/plock.out &
lockpid=$!
wait_until 5 grep -q held /tmp/plock.out
hook_case "a busy store does not stop apt" 15
kill $lockpid 2>/dev/null || true
wait $lockpid 2>/dev/null || true

echo "  -- keeping and deleting"
rsays "a point can be pinned" '.done == 1' "$(post actions/restore/pin "{\"target\":\"$id\"}")"
del() { post actions/restore/delete "{\"target\":\"$1\",\"token\":\"$(post actions/restore/delete "{\"target\":\"$1\",\"preview\":true}" | jq -r '.token // empty')\"}"; }
rsays "a pinned one is not deleted" '(.done // 0) == 0' "$(del "$id")"
rsays "nor the newest after which all was well" '(.done // 0) == 0' "$(del "$(points | jq -r '[.points[] | select(.kept)][0].id')")"
rsays "another one is" '.done == 1' "$(del "$back")"
check "and is gone" test ! -e "$store/$back"
rsays "consent is taken back" '.done == 1' "$(post actions/restore/setup '{"target":"light","params":{"hook":"false","keep":"20"}}')"
check "the hook sleeps again" test ! -e $store/hook
for m in 'restore.read {"id":"../../etc"}' 'restore.create {"trigger":"update","packages":["/x.deb"],"download":"no"}' 'restore.preview {"point":"x","include":[]}'; do
	# shellcheck disable=SC2086 # a method and its params
	check "refused: $m" call_says "bad" $m
done
check "the broker gained no capability for it" test "$(systemctl show -p CapabilityBoundingSet --value hearth-broker.service)" = "cap_sys_rawio cap_sys_admin"

rm -f /usr/local/lib/hearth-broker.real /root/fake-broker
dpkg --purge rp-svc rp-old rp-gone rp-core rp-data rp-added >/dev/null 2>&1 || true
systemctl stop itest-points.service
rm -rf /etc/apt/sources.list.d/itest-points.sources /etc/apt/apt.conf.d/99itest-points $rprules /usr/share/keyrings/itest-points.gpg
mv /root/sources.away/sources.list /etc/apt/ 2>/dev/null || true
mv /root/sources.away/* /etc/apt/sources.list.d/ 2>/dev/null || true
systemctl daemon-reload
