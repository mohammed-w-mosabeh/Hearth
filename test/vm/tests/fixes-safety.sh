# The fix engine when things go wrong: killed half way, packages that others
# need, undo from a terminal without Hearth, and Hearth's own removal.
# Needs fixes-lib.sh beside it.
. ./fixes-lib.sh
snap >/tmp/before

echo "--- killed in the middle"
d=$(fixd DryRunRecipe '{"id":"t-slow"}')
fixd ApplyRecipe "{\"id\":\"t-slow\",\"plan\":\"$(jq -r .plan <<<"$d")\"}" >/dev/null &
for _ in $(seq 120); do # until dpkg runs the package's own script
	[ "$(dpkg-query -W -f '${db:Status-Abbrev}' fw-slow 2>/dev/null)" = 'iF ' ] && break; sleep 1
done
is "dpkg is at work" "$(dpkg-query -W -f '${db:Status-Abbrev}' fw-slow)" 'iF '
systemctl kill -s KILL hearth-fixd.service; wait
r=$(fixd ListFixes); is "nothing waits half done" "$(jq -r '.fixes[0] | .state + " " + .error' <<<"$r")" 'failed interrupted, and undone'
snap >/tmp/after; is "and nothing is left" "$(diff /tmp/before /tmp/after | head -5)" ''

echo "--- packages others need"
r=$(apply t-package); i=$(id "$r"); apt-get -yqq install fw-user >/dev/null 2>&1
r=$(fixd Revert "{\"id\":$i}"); is "they stay, and it says so" "$(state "$r")" 'failed*fw-user needs a package*'
is "still installed" "$(dpkg-query -W -f '${db:Status-Abbrev}' fw-test)" 'ii '
apt-get -yqq purge fw-user >/dev/null 2>&1

echo "--- from a terminal, Hearth stopped, no message bus"
apply t-udev >/dev/null; apply t-quirk >/dev/null; apply t-sysfs >/dev/null
systemctl stop hearth-fixd.socket hearth-fixd.service hearth-netd.service
export DBUS_SYSTEM_BUS_ADDRESS=unix:path=/nonexistent DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent
hearth-tabib status | head -3
is "undoes them all" "$(hearth-tabib revert-all | grep -c '  reverted ')" 4
is "nothing more to undo" "$(hearth-tabib revert-all)" 'Nothing to undo.'
unset DBUS_SYSTEM_BUS_ADDRESS DBUS_SESSION_BUS_ADDRESS
snap >/tmp/after; is "all as before" "$(diff /tmp/before /tmp/after | head -5)" ''
is "in the audit log" "$(grep -c '"cmd":"RevertAll"' /var/log/hearth/audit.log)" 2
is "only root" "$(setpriv --reuid=owner --regid=owner --init-groups hearth-tabib revert-all 2>&1)" '*needs root*'

echo "--- the package goes"
systemctl start hearth-fixd.socket
apply t-udev >/dev/null
is "removing Hearth says what stays" "$(dpkg -r hearth 2>&1 | grep -c 'hardware fixes made by Tabib stay')" 1
dpkg -P hearth 2>&1 | grep -i restore
is "a purge keeps the restore point" "$(ls /var/lib/hearth/tabib/restore | wc -l)" '[1-9]*'
dpkg -i ./*.deb >/dev/null 2>&1
is "and Hearth undoes it when it is back" "$(hearth-tabib revert-all | grep -c '  reverted ')" 1
finish
