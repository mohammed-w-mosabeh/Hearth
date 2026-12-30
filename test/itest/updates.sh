# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# Updates explained (docs/specs/plus.md C2, R6): every reason, one by one, from
# signed sources made here, with the real apt, dpkg, PackageKit and polkit.
echo "== updates explained (R6)"
usermod -aG hearth "$user"
systemctl restart user@$uid.service
wait_until 30 systemctl is-active user@$uid.service || fail "user manager restarted"
asuser systemctl --user start hearthd.service || true
wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back"
key=$(api_key)
upd=/srv/updrepo
hearth-itest-updrepo $upd
chmod -R a+rX $upd/www
systemd-run --quiet --unit=itest-updrepo.service -p DynamicUser=yes /usr/bin/python3 -m http.server --bind 127.0.0.1 --directory $upd/www 8199
wait_until 10 port_open 8199 || fail "the test sources are served"
mkdir -p /root/sources.away
mv /etc/apt/sources.list.d/* /root/sources.away/ 2>/dev/null || true
[ ! -s /etc/apt/sources.list ] || mv /etc/apt/sources.list /root/sources.away/
install -m 0644 $upd/itest.gpg /usr/share/keyrings/itest.gpg
src=/etc/apt/sources.list.d/itest.sources
stanza() { printf '%sTypes: deb\nURIs: http://127.0.0.1:8199/%s\nSuites: %s\nComponents: main\nSigned-By: /usr/share/keyrings/itest.gpg\n\n' "${3:-}" "$1" "$2"; }
{ stanza main trixie; stanza security trixie-security; stanza back trixie-backports; stanza next forky $'Enabled: no\n'; } >$src
cp $src /root/itest.sources
printf '# itest\nPackage: upd-pinned\nPin: version 1.0\nPin-Priority: 1001\n' >/etc/apt/preferences.d/itest-pin
dpkg -i $upd/debs/*.deb >/dev/null 2>&1 || fail "the old versions are installed"
apt-get update -qq || fail "apt reads the test sources"
# On, whatever an earlier section has left.
printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' >/etc/apt/apt.conf.d/20auto-upgrades
systemctl daemon-reload
systemctl start upd-plain.service
cat >/etc/polkit-1/rules.d/55-hearth-itest-updates.rules <<'RULES'
polkit.addRule(function(action, subject) {
	var ok = ["org.freedesktop.packagekit.system-sources-refresh", "org.freedesktop.packagekit.system-update", "org.hearth.packages.hold"];
	if (ok.indexOf(action.id) >= 0 && subject.user == "tester") {
		return polkit.Result.YES;
	}
});
RULES
sleep 1 # polkitd reloads rules on change

look() { post updates/look '{"force":true}'; }
ask_sources() { post updates/check "${1:-{\}}"; }
why() { jq -c --arg n "$1" '[.reasons[] | select(.name == $n)][0]' <<<"$view"; }
found() { jq -c --arg k "$1" '[.findings[] | select(.kind == $k)][0]' <<<"$view"; }
says() { # says "description" jq-filter json
	if jq -e "$2" >/dev/null 2>&1 <<<"$3"; then pass "$1"; else fail "$1: ${3:0:600}"; fi
}
code_of() { curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $key" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:$port/api/v1/$1"; }
act() { # act kind/name target: preview, then run
	local tok
	tok=$(post "actions/$1" "{\"target\":\"$2\",\"preview\":true}" | jq -r '.token // empty')
	post "actions/$1" "{\"target\":\"$2\",\"token\":\"$tok\"}"
}

says "a package is held through Hearth" '.done == 1' "$(post actions/package/hold '{"target":"upd-held"}')"
t0=$(date +%s%N)
view=$(look)
echo "  a look took $((($(date +%s%N) - t0) / 1000000)) ms: $(jq -c '[.packages, (.updates | length), (.reasons | length)]' <<<"$view")"
says "the waiting updates are the plain ones" '[.updates[].name] | sort == ["upd-plain", "upd-sec"]' "$view"
says "the security update is marked, with its source" '.updates[] | select(.name == "upd-sec") | .security and .source == "http://127.0.0.1:8199/security trixie-security"' "$view"
says "a jump to a new major version is marked" '.updates[] | select(.name == "upd-plain") | .major and .old == "1.0" and .new == "2.0" and .size > 0 and .disk == 1024000' "$view"
says "a running service it restarts is named" '.updates[] | select(.name == "upd-plain") | .services == ["upd-plain.service"]' "$view"
says "the summary counts them" '.summary | .updates == 2 and .security == 1 and .major == 1 and .services == 1' "$view"
says "held: says since when" '.kind == "held" and .newest == "2.0" and .since > 0' "$(why upd-held)"
says "pinned: names file, line and priority" '.kind == "pinned" and .file == "/etc/apt/preferences.d/itest-pin" and .line == 2 and .priority == 1001' "$(why upd-pinned)"
says "needs a new package" '.kind == "changes" and .add[0].name == "upd-newlib" and .remove == null' "$(why upd-adds)"
says "needs a package removed" '.kind == "changes" and .remove[0].name == "upd-rival"' "$(why upd-removes)"
says "blocked: the chain leads to what is missing" '.kind == "blocked" and (.chain | join(" ") | contains("upd-mid") and contains("upd-absent"))' "$(why upd-blocked)"
says "phased, with its share" '.kind == "phased" and .percent == 1' "$(why upd-phased)"
says "newer only in backports" '.kind == "other_source" and .source == "http://127.0.0.1:8199/back trixie-backports" and .line == 13' "$(why upd-back)"
says "installed by hand: no source" '.kind == "no_source"' "$(why upd-hand)"
says "automatic updates leave out sources they are not set to use" '[.findings[] | select(.kind == "auto_skips") | .count] == [1, 1]' "$view"
echo 'APT::Periodic::Unattended-Upgrade "0";' >/etc/apt/apt.conf.d/99itest
says "automatic updates are off" '[.findings[] | select(.kind == "auto_off")][0].count == 2' "$(look)"
rm /etc/apt/apt.conf.d/99itest
for f in source offline old_lists no_security mixed interrupted; do says "nothing is said about $f" '. == null' "$(found $f)"; done

echo "  -- the same under other languages"
plain_view=$(jq -S 'del(.time)' <<<"$view")
for l in de_DE:de:Installiert ar_JO:ar:.; do
	IFS=: read -r loc lang word <<<"$l"
	check "apt really speaks $lang" grep -q "$word" <<<"$(LANG=$loc.UTF-8 LANGUAGE=$lang apt-cache policy bash)"
	asuser systemctl --user set-environment LANG=$loc.UTF-8 LC_ALL=$loc.UTF-8 LANGUAGE=$lang
	asuser systemctl --user restart hearthd.service
	wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back in $lang"
	key=$(api_key)
	other=$(look | jq -S 'del(.time)')
	if [ "$other" = "$plain_view" ]; then pass "the answer is the same in $lang"; else
		fail "the answer is the same in $lang"
		diff <(echo "$plain_view") <(echo "$other") | head -20
	fi
done
asuser systemctl --user unset-environment LANG LC_ALL LANGUAGE
asuser systemctl --user restart hearthd.service
wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back"
key=$(api_key)

echo "  -- what is new"
n=$(post updates/news '{"name":"upd-plain","arch":"all"}')
says "only the entries newer than the installed version" '.from == "source" and (.entries | length) == 1 and .entries[0].version == "2.0" and .entries[0].cves == ["CVE-2099-12342"]' "$n"
says "HTML in a changelog stays text" '.entries[0].text | contains("<img src=x onerror=alert(1)>")' "$n"
says "it is kept, so a second look fetches nothing" '.from == "source"' "$(systemctl stop itest-updrepo.service; post updates/news '{"name":"upd-plain","arch":"all"}')"
says "without a connection it says so" '.skipped == "offline"' "$(post updates/news '{"name":"upd-sec","arch":"all"}')"
systemd-run --quiet --unit=itest-updrepo.service -p DynamicUser=yes /usr/bin/python3 -m http.server --bind 127.0.0.1 --directory $upd/www 8199
wait_until 10 port_open 8199 || fail "the test sources are served again"
says "a source without a changelog says so" '.from == "" and (.skipped // "") == ""' "$(post updates/news '{"name":"upd-back","arch":"all"}')"
says "NEWS.Debian is read out of the package" '.from == "package" and (.news[0].text | contains("<b>Read this</b>"))' "$(post updates/news '{"name":"upd-adds","arch":"all","package":true}')"
check "a package that is not waiting is refused" test "$(code_of updates/news '{"name":"bash","arch":"amd64"}')" = 404
check "and so is a path" test "$(code_of updates/news '{"name":"../../etc/passwd","arch":"all"}')" = 404
check "nothing is left in the folder" test -z "$(ls -d /home/$user/.local/share/hearth/updates/news-* 2>/dev/null)"

echo "  -- the sources"
lists() { find /var/lib/apt/lists /var/cache/apt -printf '%p %T@ %s\n' | sort | sha256sum; }
before=$(lists)
view=$(ask_sources)
says "sources in order" '.checked > 0 and ([.sources[] | select(.problem)] | length) == 0' "$view"
for k in expired:expired renamed:renamed tampered:tampered unsigned:unsigned gone:not_found otherkey:key; do
	hearth-itest-updrepo $upd break "${k%:*}"
	view=$(ask_sources)
	says "a source that is ${k%:*}: what is wrong, file and line" ".problem.kind == \"${k#*:}\" and .file == \"$src\" and .line == 13" "$(found source)"
done
hearth-itest-updrepo $upd mend
sed 's/^Components: main$/Components: main extra/' /root/itest.sources >$src
view=$(ask_sources)
says "a component that is not there" '.problem.kind == "component" and .problem.value == "extra"' "$(found source)"
{ cat /root/itest.sources; stanza main trixie | sed 's/8199/9/'; } >$src
view=$(ask_sources)
says "a server that is down" '.problem.kind == "unreachable" and .line == 26' "$(found source)"
echo 'deb http://127.0.0.1:8199/main' >/etc/apt/sources.list.d/itest-bad.list
cp /root/itest.sources $src
view=$(ask_sources)
says "a line that cannot be read" '.problem.kind == "malformed" and .file == "/etc/apt/sources.list.d/itest-bad.list" and .line == 1' "$(found source)"
says "then nothing is called up to date" '.unreadable and .updates == []' "$view"
rm /etc/apt/sources.list.d/itest-bad.list
systemctl stop itest-updrepo.service
view=$(ask_sources)
says "all of them down is one finding" '.count == 3' "$(found offline)"
systemd-run --quiet --unit=itest-updrepo.service -p DynamicUser=yes /usr/bin/python3 -m http.server --bind 127.0.0.1 --directory $upd/www 8199
wait_until 10 port_open 8199 || fail "the test sources are served again"
view=$(ask_sources '{"disabled":true}')
says "newer only in a source that is switched off" '.kind == "disabled_source" and .newest == "2.0" and .line == 19' "$(why upd-next)"
says "and nothing is wrong any more" '. == null' "$(found source)"
check "the system's own lists and cache were not touched" test "$(lists)" = "$before"

echo "  -- the system"
sed '/security/,/^$/d' /root/itest.sources >$src
view=$(look)
says "no security source" '.severity == "crit"' "$(found no_security)"
sed 's|^\(URIs: .*security\)$|\1\nEnabled: no|' /root/itest.sources >$src
view=$(look)
says "or one that is switched off, with its line" ".severity == \"crit\" and .file == \"$src\" and .line == 7" "$(found no_security)"
{ cat /root/itest.sources; stanza debt trixie; stanza debf forky; } >$src
apt-get update -qq
view=$(look)
says "sources of two releases, and the packages from the other" '.groups.forky == ["upd-forky"]' "$(found mixed)"
cp /root/itest.sources $src
apt-get update -qq
touch -d '30 days ago' /var/lib/apt/lists/partial /var/lib/apt/periodic/update-success-stamp 2>/dev/null || touch -d '30 days ago' /var/lib/apt/lists/partial
view=$(look)
says "old lists, with their time" '.time > 0' "$(found old_lists)"
says "fetching them through Hearth" '.done == 1' "$(post actions/updates/refresh '{"target":"all"}')"
view=$(pkgs_api updates)
says "makes them new" '. == null' "$(found old_lists)"

printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' >/etc/apt/apt.conf.d/20auto-upgrades
mkdir -p /var/log/unattended-upgrades
printf '%s,001 INFO Starting unattended upgrades script\n%s,002 ERROR Lock could not be acquired (<b>another</b> package manager running?)\n' "$(date '+%F %T')" "$(date '+%F %T')" >/var/log/unattended-upgrades/unattended-upgrades.log
chown root:adm /var/log/unattended-upgrades /var/log/unattended-upgrades/unattended-upgrades.log
chmod 0750 /var/log/unattended-upgrades
chmod 0640 /var/log/unattended-upgrades/unattended-upgrades.log
view=$(look)
says "a source automatic updates skip" '.count == 1 and .source == "http://127.0.0.1:8199/main trixie"' "$(found auto_skips)"
says "why the last automatic run failed, from a log the user cannot read" '.items | join(" ") | contains("<b>another</b>")' "$(found auto_failed)"
check "the broker's log method takes no file" call_says "takes no params" updates.unattended '{"file":"/etc/shadow"}'
rm -f /etc/apt/apt.conf.d/20auto-upgrades

echo "  -- an update that is installed, but still runs"
cp -L /usr/lib/x86_64-linux-gnu/libz.so.1 /usr/lib/itest-old.so
mkdir -p /etc/systemd/system/upd-plain.service.d
printf '[Service]\nDynamicUser=yes\nEnvironment=LD_PRELOAD=/usr/lib/itest-old.so\n' >/etc/systemd/system/upd-plain.service.d/itest.conf
systemctl daemon-reload
systemctl restart upd-plain.service
sleep 1
rm -f /usr/lib/itest-old.so /var/lib/hearth/needrestart.out

echo "  -- updating"
p=$(post actions/package/update '{"target":"upd-adds:all","preview":true}')
echo "  full upgrade of one: $(jq -c '[.items[] | [.name, .detail]]' <<<"$p")"
says "the full upgrade's preview lists what is added" '[.items[].name] | sort == ["upd-adds", "upd-newlib"]' "$p"
p=$(post actions/package/update '{"target":"upd-removes:all","preview":true}')
echo "  with a removal: $(jq -c '[.items[] | [.name, .detail]]' <<<"$p")"
says "one that removes a package must be typed" '(.confirm | length) > 0 and ([.items[] | select(.detail | startswith("removing"))][0].name == "upd-rival")' "$p"
# Nobody may update packages without the password now, and the download still works.
upd_rules=/etc/polkit-1/rules.d/55-hearth-itest-updates.rules
sed -i 's/"org.freedesktop.packagekit.system-update", //' $upd_rules
sleep 1
says "the download asks for no password, and installs nothing" '.done >= 1' "$(post actions/package/download '{"target":"upd-plain:all"}')"
check "so the version is the old one" test "$(dpkg-query -W -f '${Version}' upd-plain)" = 1.0
sed -i 's/var ok = \[/&"org.freedesktop.packagekit.system-update", /' $upd_rules
sleep 1
check "and installs nothing" test "$(dpkg-query -W -f '${Version}' upd-plain)" = 1.0
check "the package is there" test -n "$(ls /var/cache/apt/archives/upd-plain_2.0_all.deb 2>/dev/null)"
says "then it is installed" '.done >= 1' "$(act package/update upd-plain:all)"
check "in its new version" test "$(dpkg-query -W -f '${Version}' upd-plain)" = 2.0
says "an unhold lets the package follow" '.done == 1' "$(post actions/package/unhold '{"target":"upd-held"}')"
view=$(look)
says "and it waits as an update" '[.updates[].name] | index("upd-held") != null and index("upd-plain") == null' "$view"
asuser systemctl --user restart hearthd.service # needrestart is asked once an hour
wait_until 15 curl -fsS "http://127.0.0.1:$port/api/v1/health" || fail "hearthd back"
key=$(api_key)
pkgs_api restart >/dev/null
sleep 3
view=$(look)
says "a package whose old version still runs" '.kind == "restart" and .services == ["upd-plain.service"]' "$(why upd-plain)"
systemctl stop upd-plain.service

echo "  -- interrupted"
repair_unit=$(systemctl show -p ExecStart --value hearth-updates-repair.service)
check "the repair is one fixed command" grep -q 'argv\[\]=/usr/bin/dpkg --force-confdef --force-confold --configure -a ;' <<<"$repair_unit"
check "it asks every time (auth_admin, no keep)" grep -Pzq '(?s)org\.hearth\.updates\.repair">.*?<allow_active>auth_admin</allow_active>' "$policy"
check "with nothing to repair it refuses" call_says "nothing is half done" updates.repair
check "and takes no params" call_says "takes no params" updates.repair '{"unit":"x"}'
b=/root/upd-broken
mkdir -p $b/DEBIAN
printf 'Package: upd-broken\nVersion: 1.0\nArchitecture: all\nMaintainer: itest <itest@example.invalid>\nDescription: test\n' >$b/DEBIAN/control
printf '#!/bin/sh\n[ -e /run/itest-mended ] || { echo "itest: <i>not yet</i>"; exit 1; }\n' >$b/DEBIAN/postinst
chmod 0755 $b/DEBIAN/postinst
dpkg-deb --root-owner-group --build $b /root/upd-broken.deb >/dev/null
dpkg -i /root/upd-broken.deb >/dev/null 2>&1 || true
view=$(look)
says "a package left half done" '.severity == "crit" and .items == ["upd-broken: half-configured"]' "$(found interrupted)"
says "no repair without the administrator" '(.done // 0) == 0' "$(act updates/repair all)"
check "nothing was started" test "$(dpkg-query -W -f '${db:Status-Status}' upd-broken)" = half-configured
sed -i 's/"org.hearth.packages.hold"/"org.hearth.packages.hold", "org.hearth.updates.repair"/' /etc/polkit-1/rules.d/55-hearth-itest-updates.rules
sleep 1
python3 -c 'import fcntl, time; f = open("/var/lib/dpkg/lock-frontend", "w"); fcntl.lockf(f, fcntl.LOCK_EX); print("held", flush=True); time.sleep(8)' >/tmp/lock.out &
lockpid=$!
wait_until 5 grep -q held /tmp/lock.out
check "it refuses while another program changes packages" call_says "another program" updates.repair
kill $lockpid 2>/dev/null || true
wait $lockpid 2>/dev/null || true
r=$(act updates/repair all)
echo "  a repair that fails: ${r:0:300}"
says "a repair that fails says why, in dpkg's words" '.failed[0].detail | contains("<i>not yet</i>")' "$r"
touch /run/itest-mended
says "and one that works says so" '.done == 1 and (.failed | length) == 0' "$(act updates/repair all)"
check "the package is whole" test "$(dpkg-query -W -f '${db:Status-Status}' upd-broken)" = installed
view=$(pkgs_api updates)
says "the finding is gone" '. == null' "$(found interrupted)"
check "the broker gained no capability for it" test "$(systemctl show -p CapabilityBoundingSet --value hearth-broker.service)" = "cap_sys_rawio cap_sys_admin"

dpkg --purge upd-broken upd-plain upd-sec upd-held upd-pinned upd-removes upd-phased upd-back upd-next upd-hand upd-gone upd-adds upd-newlib upd-rival upd-blocked upd-mid upd-trixie upd-forky >/dev/null 2>&1 || true
systemctl stop itest-updrepo.service
rm -rf /etc/apt/sources.list.d/itest.sources /etc/apt/apt.conf.d/99itest /etc/apt/preferences.d/itest-pin /etc/polkit-1/rules.d/55-hearth-itest-updates.rules /etc/systemd/system/upd-plain.service.d
mv /root/sources.away/sources.list /etc/apt/ 2>/dev/null || true
mv /root/sources.away/* /etc/apt/sources.list.d/ 2>/dev/null || true
systemctl daemon-reload
