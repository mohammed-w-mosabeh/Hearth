#!/bin/sh
# Debian maintainer script (dpkg runs it with /bin/sh); not part of hearthd.
set -e

if [ -d /run/systemd/system ]; then
	systemctl daemon-reload >/dev/null 2>&1 || true
fi

# The boot menu's rescue entry goes with the program it starts (SECURITY S32).
if { [ "$1" = "remove" ] || [ "$1" = "purge" ]; } && grep -qs 'hearth-rescue' /boot/grub/grub.cfg; then
	update-grub >/dev/null 2>&1 || echo "hearth: run update-grub to take the rescue entry out of the boot menu" >&2
fi

# Per-user data (~/.config/hearth, ~/.local/share/hearth) belongs to each user
# and is left alone, per Debian policy. Everything system-wide goes on purge:
# the --global enable symlink, the broker's state (its audit log) and the
# hearth group if nobody is in it any more, and the helpers' audit log.
if [ "$1" = "purge" ]; then
	rm -f /etc/systemd/user/default.target.wants/hearthd.service
	rm -f /etc/systemd/system/sockets.target.wants/hearth-broker.socket
	rm -f /etc/systemd/system/sockets.target.wants/hearth-pathcheck.socket /etc/systemd/system/sockets.target.wants/hearth-samba.socket
	rm -f /etc/systemd/system/sockets.target.wants/hearth-fixd.socket
	rm -f /etc/systemd/system/multi-user.target.wants/hearth-netd.service /etc/systemd/system/multi-user.target.wants/var-lib-hearth-points-debs.mount
	# The helpers' audit log (SECURITY S26) and its rotations.
	rm -rf /var/log/hearth
	rm -f /etc/systemd/system/timers.target.wants/hearth-removed-clean.timer
	rm -f /etc/systemd/system/timers.target.wants/hearth-config-snapshot.timer
	rm -f /etc/systemd/system/timers.target.wants/hearth-system-backup.timer
	# The system's own backup (SECURITY S33) is on another disk or a server and
	# stays there. Its password goes with the rest of root's folder.
	keptsystem=""
	[ ! -f /var/lib/hearth/sysbackup/plan.json ] || keptsystem=1
	# App backups (SECURITY S12d) and uninstall archives (S16l) are the
	# owner's data: purge keeps /var/lib/hearth/backups and
	# /var/lib/hearth/removed when they hold an archive, and says so.
	kept=""
	keptremoved=""
	if [ -d /var/lib/hearth/backups ] && find /var/lib/hearth/backups -name '*.tar.zst' -type f | grep -q .; then
		kept=1
	fi
	if [ -d /var/lib/hearth/removed ] && find /var/lib/hearth/removed -name '*.tar.zst' -type f | grep -q .; then
		keptremoved=1
	fi
	# Restore points of hardware fixes that are still in place (SECURITY
	# S26): without them nothing could undo those.
	kepttabib=""
	if grep -qsE '"state": "(applied|verified|trial|applying|reverting)"' /var/lib/hearth/tabib/restore/*.json; then
		kepttabib=1
	fi
	# The config history (SECURITY S29) is kept too: it tells what /etc was.
	kepthist=""
	if [ -d /var/lib/hearth/confhist/snaps ] && find /var/lib/hearth/confhist/snaps -name '*.gz' -type f | grep -q .; then
		kepthist=1
	fi
	# Restore points (SECURITY S31) are kept as well, without the consent to
	# apt's hook.
	keptpoints=""
	rm -rf /var/lib/hearth/points/hook /var/lib/hearth/points/open /var/lib/hearth/points/stage
	if [ -d /var/lib/hearth/points ] && find /var/lib/hearth/points -mindepth 2 \( -name point.json -o -path '*/fulls/*.json' \) -type f | grep -q .; then
		keptpoints=1
	fi
	# The full ones (SECURITY S32) may be on another disk. They stay, but
	# none is made by itself after a new installation.
	place=$(readlink /var/lib/hearth/points/place 2>/dev/null || true)
	[ ! -f /var/lib/hearth/points/full.json ] || sed -i 's/"on":true/"on":false/' /var/lib/hearth/points/full.json
	if [ -n "$kept" ] || [ -n "$keptremoved" ] || [ -n "$kepttabib" ] || [ -n "$kepthist" ] || [ -n "$keptpoints" ]; then
		find /var/lib/hearth -mindepth 1 -maxdepth 1 ! -name backups ! -name removed ! -name tabib ! -name confhist ! -name points -exec rm -rf {} +
		[ -n "$kepthist" ] || rm -rf /var/lib/hearth/confhist
		[ -n "$keptpoints" ] || rm -rf /var/lib/hearth/points
		[ -n "$kepttabib" ] || rm -rf /var/lib/hearth/tabib
		[ -n "$kept" ] || rm -rf /var/lib/hearth/backups
		[ -n "$keptremoved" ] || rm -rf /var/lib/hearth/removed
		[ ! -d /var/lib/hearth/backups ] || find /var/lib/hearth/backups -name '.*' -type f -delete
	else
		rm -rf /var/lib/hearth
	fi
	rm -rf /run/hearth
	# App backup schedules set through Hearth (SECURITY S12d).
	rm -f /etc/systemd/system/hearth-backup-*.timer /etc/systemd/system/timers.target.wants/hearth-backup-*.timer
	# A Lynis schedule set through Hearth (SECURITY S16h).
	rm -f /etc/systemd/system/hearth-lynis.timer /etc/systemd/system/timers.target.wants/hearth-lynis.timer
	# Limits set through Hearth (SECURITY S16d). Other drop-ins stay.
	for f in /etc/systemd/system/*.service.d/hearth.conf; do
		[ -e "$f" ] || continue
		rm -f "$f"
		rmdir "${f%/*}" 2>/dev/null || true
	done
	if [ -d /run/systemd/system ]; then
		systemctl daemon-reload >/dev/null 2>&1 || true
	fi
	if [ -n "$kept" ]; then
		echo "hearth: app backups kept in /var/lib/hearth/backups; remove the folder to delete them" >&2
	fi
	if [ -n "$kepthist" ]; then
		echo "hearth: the history of /etc is kept in /var/lib/hearth/confhist; remove the folder to delete it" >&2
	fi
	if [ -n "$keptpoints" ]; then
		echo "hearth: restore points kept in /var/lib/hearth/points; remove the folder to delete them" >&2
	fi
	if [ -n "$keptsystem" ]; then
		echo "hearth: the backup of the system stays where it is; only its recovery kit opens it now" >&2
	fi
	if [ -n "$place" ]; then
		echo "hearth: more of the restore points is kept in ${place%/debs}; remove the folder to delete it" >&2
	fi
	if [ -n "$kepttabib" ]; then
		echo "hearth: restore points of hardware fixes kept in /var/lib/hearth/tabib" >&2
	fi
	if [ -n "$keptremoved" ]; then
		echo "hearth: uninstall archives kept in /var/lib/hearth/removed; remove the folder to delete them" >&2
	fi
	members=$(getent group hearth | cut -d: -f4)
	if getent group hearth >/dev/null && [ -z "$members" ]; then
		groupdel hearth >/dev/null 2>&1 || true
	fi
fi
