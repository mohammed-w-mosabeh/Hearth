#!/bin/sh
# Debian maintainer script (dpkg runs it with /bin/sh); not part of hearthd.
set -e

if [ "$1" = "configure" ]; then
	# Members of this group may use hearth-broker, hearth-netd and
	# hearth-fixd (SECURITY S11, S26). Nobody is added automatically:
	# joining it is the administrator's decision. sysusers.d/hearth.conf
	# says the same for systems that create groups from it.
	if ! getent group hearth >/dev/null; then
		groupadd --system hearth
	fi
	# /run/hearth, /var/lib/hearth/netd, /var/log/hearth and the helpers'
	# audit log (SECURITY S26), now rather than at the next boot.
	systemd-tmpfiles --create hearth.conf >/dev/null 2>&1 || true
	if [ -d /run/systemd/system ]; then
		systemctl daemon-reload >/dev/null 2>&1 || true
		systemctl enable --now hearth-broker.socket >/dev/null 2>&1 || true
		# Hissa's network helper is resident; Tabib's starts on demand.
		systemctl enable hearth-netd.service >/dev/null 2>&1 || true
		systemctl restart hearth-netd.service >/dev/null 2>&1 || true
		systemctl enable --now hearth-fixd.socket >/dev/null 2>&1 || true
		systemctl enable --now hearth-pathcheck.socket hearth-samba.socket >/dev/null 2>&1 || true
		systemctl enable --now hearth-removed-clean.timer >/dev/null 2>&1 || true
		# Saved package files on another disk (SECURITY S32); it does
		# nothing until one is chosen.
		systemctl enable --now var-lib-hearth-points-debs.mount >/dev/null 2>&1 || true
		# The config history: /etc as it is now, then every hour (SECURITY S29).
		systemctl enable --now hearth-config-snapshot.timer >/dev/null 2>&1 || true
		systemctl start --no-block hearth-config-snapshot.service >/dev/null 2>&1 || true
		# The system's own backup (SECURITY S33); it does nothing until one is
		# set up.
		systemctl enable --now hearth-system-backup.timer >/dev/null 2>&1 || true
	fi
	# The boot menu's rescue entry, when full restore points were on before.
	if grep -qs '"on":true' /var/lib/hearth/points/full.json && [ -f /boot/grub/grub.cfg ] && ! grep -qs 'hearth-rescue' /boot/grub/grub.cfg; then
		update-grub >/dev/null 2>&1 || true
	fi
	# Start hearthd at login for every user.
	systemctl --global enable hearthd.service >/dev/null 2>&1 || true
	echo "Hearth installed. It starts at your next login, or now with:"
	echo "  systemctl --user start hearthd"
	echo "For Docker, other system changes and the Hissa and Tabib helpers,"
	echo "add yourself to the hearth group"
	echo "and log in again:"
	echo "  sudo usermod -aG hearth \$USER"
fi
