# shellcheck shell=bash
# Read by check.sh, whose helpers it uses.
# Full restore points (docs/specs/plus.md C3, R8) as far as a container goes:
# its root is no disk of its own, so here they must refuse in words, change
# nothing and leave light points alone. Points that are made, cut off and gone
# back to are in test/vm/tests/full.sh.
echo "== full restore points (R8)"
key=$(api_key)
fsays() { # fsays NAME JQ JSON
	check "$1" jq -e "$2" <<<"$3"
	jq -e "$2" >/dev/null 2>&1 <<<"$3" || echo "  $3" | head -c 600
}
full=/var/lib/hearth/points
fsays "they are off at first" '.settings.on == false and .points == [] and .menu == false and .restart == false' "$(pkgs_api restore/full)"
r=$(post restore/full/ready '{"place":"","binds":{}}')
fsays "the check ends in its sandbox and says why not" '.provider == "" and (.why | IN("filesystem", "no_grub", "zfs", "systemd_boot"))' "$r"
check "the unit that checks ran without a fault" test "$(systemctl show -p Result --value hearth-full-plan.service)" = success
for u in hearth-full-plan hearth-full hearth-full-restore; do
	check "$u is not left running" not systemctl is-active --quiet $u.service
	check "$u has no network and few rights" test "$(systemctl show -p PrivateNetwork -p NoNewPrivileges --value $u.service | tr '\n' ' ')" = "yes yes "
done
r=$(post actions/restore/full-setup '{"target":"full","params":{"on":"true","auto":"true","keep":"5","place":"","binds":""}}')
fsays "they cannot be turned on without the password" '(.done // 0) == 0' "$r"
frules=/etc/polkit-1/rules.d/57-hearth-itest-full.rules
echo 'polkit.addRule(function(a, s) { if (a.id.indexOf("org.hearth.restore.") == 0 && s.user == "'"$user"'") return polkit.Result.YES; });' >$frules
sleep 2
r=$(post actions/restore/full-setup '{"target":"full","params":{"on":"true","auto":"true","keep":"5","place":"","binds":""}}')
fsays "nor with it, where they are not possible" '(.done // 0) == 0' "$r"
fsays "and stay off" '.settings.on == false' "$(pkgs_api restore/full)"
r=$(post restore/full/auto '{"op":"update-all","target":"all","light":""}')
check "an update goes on without one" not grep -q '"id":"2' <<<"$r"
for m in 'restore.full.rollback {"id":"../../etc","hash":"x"}' 'restore.full.setup {"on":true,"auto":true,"keep":5,"place":"/dev/sda","binds":{}}' 'restore.full.ready {"place":"","binds":{"../etc":true}}' 'restore.full.create {"trigger":"update","packages":[]}'; do
	# shellcheck disable=SC2086 # a method and its params
	check "refused: $m" call_says "bad" $m
done
check "no folder for them was made" test -z "$(find / -xdev -maxdepth 3 -name hearth-points 2>/dev/null)"

check "hearth-rescue is one static program" grep -q 'not a dynamic executable\|statically linked' <<<"$(ldd /usr/bin/hearth-rescue 2>&1)"
check "it needs root" not asuser /usr/bin/hearth-rescue list
r=$(hearth-rescue list 2>&1)
check "it lists the light points" grep -q 'packages only' <<<"$r"
check "in plain letters" not grep -qP '[^\x00-\x7F]' <<<"$r"
check "it stops when nothing is typed" not timeout 10 hearth-rescue </dev/null
check "it changes nothing without YES" grep -q 'Nothing was changed' <<<"$(printf '5\nyes\n0\n' | timeout 20 hearth-rescue 2>&1)"
check "the boot menu gets no entry while they are off" test -z "$(sh /etc/grub.d/42_hearth_rescue 2>&1)"
rm -f $frules
# systemd breaks a circle by leaving a job out, which can be a whole target.
check "no unit of Hearth makes a circle at the start" not grep -qi 'ordering cycle' <<<"$(systemd-analyze verify multi-user.target 2>&1)"
