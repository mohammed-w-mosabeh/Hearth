#!/bin/sh
# Debian maintainer script (dpkg runs it with /bin/sh); not part of hearthd.
set -e

if [ "$1" = "remove" ] || [ "$1" = "purge" ]; then
	# Fixes cannot be undone here: dpkg holds the lock their packages need.
	if grep -qsE '"state": "(applied|verified|trial|applying|reverting)"' /var/lib/hearth/tabib/restore/*.json; then
		echo "hearth: hardware fixes made by Tabib stay in place. To undo them, install" >&2
		echo "hearth: Hearth again and run: sudo hearth-tabib revert-all" >&2
	fi
	systemctl --global disable hearthd.service >/dev/null 2>&1 || true
	# Stop running per-user instances so no orphaned daemon keeps the port.
	for user in $(loginctl list-users --no-legend 2>/dev/null | awk '{print $2}'); do
		systemctl --user --machine="$user@.host" stop hearthd.service >/dev/null 2>&1 || true
	done
	if [ -d /run/systemd/system ]; then
		systemctl disable --now hearth-broker.socket >/dev/null 2>&1 || true
		systemctl disable --now hearth-pathcheck.socket hearth-samba.socket >/dev/null 2>&1 || true
		systemctl stop hearth-broker.service >/dev/null 2>&1 || true
		systemctl disable --now hearth-config-snapshot.timer >/dev/null 2>&1 || true
		systemctl disable --now hearth-system-backup.timer >/dev/null 2>&1 || true
		systemctl disable --now var-lib-hearth-points-debs.mount >/dev/null 2>&1 || true
		systemctl disable --now hearth-netd.service >/dev/null 2>&1 || true
		systemctl disable --now hearth-fixd.socket >/dev/null 2>&1 || true
		systemctl stop hearth-fixd.service >/dev/null 2>&1 || true
	fi
fi
