# Debian 13 with systemd as PID 1, for `make itest`. Never used on the host.
# Build context: test/ (run.sh), so the e2e tests can be copied in.
FROM debian:13@sha256:4c25275446ca371766b8b093c696782eabce06263fccacb8d5d813b3dc44b308

ENV container=docker DEBIAN_FRONTEND=noninteractive

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus dbus-user-session libpam-systemd \
      xdg-utils curl ca-certificates iproute2 procps polkitd passwd man-db zstd \
      chromium nodejs npm \
 && rm -rf /var/lib/apt/lists/*

# Units that cannot work in a container.
RUN systemctl mask \
      systemd-firstboot.service systemd-udevd.service systemd-udev-trigger.service \
      getty.target console-getty.service systemd-remount-fs.service \
      dev-hugepages.mount sys-fs-fuse-connections.mount

# Unprivileged test user with lingering, so its user manager starts at boot.
RUN useradd --create-home --uid 1000 --shell /bin/bash tester \
 && mkdir -p /var/lib/systemd/linger \
 && touch /var/lib/systemd/linger/tester

# Browser tests (test/e2e): Playwright pinned by its lockfile (integrity
# hashes), Debian's chromium instead of a Playwright browser download.
COPY e2e/package.json e2e/package-lock.json /opt/e2e/
RUN cd /opt/e2e && PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm ci --ignore-scripts --no-audit --no-fund

# gio, the launcher's fallback (a layer of its own keeps the browser's cached).
RUN apt-get update \
 && apt-get install -y --no-install-recommends libglib2.0-bin \
 && rm -rf /var/lib/apt/lists/*

# needrestart, run for real by hearth-needrestart.service (its own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends needrestart \
 && rm -rf /var/lib/apt/lists/*

# ufw, run for real by hearth-ufw.service (its own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends ufw \
 && rm -rf /var/lib/apt/lists/*

# Lynis, run for real by hearth-lynis.service (its own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends lynis \
 && rm -rf /var/lib/apt/lists/*

# unattended-upgrades, read through the real apt-config (its own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends unattended-upgrades \
 && rm -rf /var/lib/apt/lists/*

# jq and sqlite3, for the backup checks (their own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends jq sqlite3 \
 && rm -rf /var/lib/apt/lists/*

# sudo and ACLs, for the config history: a change by hand needs a real sudo
# session in the journal (docs/specs/plus.md R5; their own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends sudo acl \
 && rm -rf /var/lib/apt/lists/*

# PackageKit (apt backend) and apt-ftparchive, for Uninstall completely:
# real removals, orphans and reinstalls from a local repository the check
# builds (ROADMAP 11.10; their own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends packagekit apt-utils \
 && rm -rf /var/lib/apt/lists/*

# Tools whose caches Fusha has them clean themselves, beside npm (their own
# layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends composer python3-pip golang-go \
 && rm -rf /var/lib/apt/lists/*

# gnupg signs the test sources of "Updates explained"; locales, because apt's
# own words change with the language (R6; their own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends gnupg locales \
 && localedef -i de_DE -f UTF-8 de_DE.UTF-8 && localedef -i ar_JO -f UTF-8 ar_JO.UTF-8 \
 && rm -rf /var/lib/apt/lists/*

# restic and servers to back up to: SFTP, restic's REST server, an S3 server
# of tests (moto), and rclone (docs/specs/plus.md R9; their own layer).
RUN apt-get update \
 && apt-get install -y --no-install-recommends restic rclone restic-rest-server openssh-server openssh-client openssl python3-moto python3-flask python3-flask-cors \
 && systemctl mask ssh.service ssh.socket \
 && rm -rf /var/lib/apt/lists/*

# The real Flatpak with the permission store, for the permissions of its apps.
# Only its packages: other checks put a stand-in for flatpak in its place and
# take it away again (docs/specs/plus.md R11; their own layer).
RUN apt-get update \
 && mkdir -p /opt/flatpak-debs/partial \
 && apt-get install -y --no-install-recommends --download-only -o Dir::Cache::archives=/opt/flatpak-debs flatpak xdg-desktop-portal busybox-static ostree \
 && rm -rf /opt/flatpak-debs/partial /opt/flatpak-debs/lock /var/lib/apt/lists/*

# Samba and a client, for the shared folders (docs/specs/plus.md R12). Only the
# packages: the page has to say first that there is none.
RUN apt-get update \
 && mkdir -p /opt/samba-debs/partial \
 && apt-get install -y --no-install-recommends --download-only -o Dir::Cache::archives=/opt/samba-debs samba smbclient \
 && rm -rf /opt/samba-debs/partial /opt/samba-debs/lock /var/lib/apt/lists/*

# NetworkManager, for a mode with a Hissa profile. Only the packages: started,
# it would take the container's network from the other tests.
RUN apt-get update \
 && mkdir -p /opt/nm-debs/partial \
 && apt-get install -y --no-install-recommends --download-only -o Dir::Cache::archives=/opt/nm-debs network-manager \
 && rm -rf /opt/nm-debs/partial /opt/nm-debs/lock /var/lib/apt/lists/*

# What changes often comes last: a changed test must not install every package
# above again, which costs some 3 GB of disk each time.
COPY e2e/playwright.config.ts e2e/global-setup.ts /opt/e2e/
COPY e2e/tests /opt/e2e/tests
COPY itest/updates.sh /usr/local/bin/hearth-itest-updates
COPY itest/updrepo.sh /usr/local/bin/hearth-itest-updrepo
COPY itest/points.sh /usr/local/bin/hearth-itest-points
COPY itest/fullpoints.sh /usr/local/bin/hearth-itest-fullpoints
COPY itest/backups.sh /usr/local/bin/hearth-itest-backups
COPY itest/proof.sh /usr/local/bin/hearth-itest-proof
COPY itest/flatpak.sh /usr/local/bin/hearth-itest-flatpak
COPY itest/samba.sh /usr/local/bin/hearth-itest-samba
COPY itest/tailnet.sh /usr/local/bin/hearth-itest-tailnet
COPY itest/mcp.sh /usr/local/bin/hearth-itest-mcp
COPY itest/secrets.sh /usr/local/bin/hearth-itest-secrets
COPY itest/hissa.sh /usr/local/bin/hearth-itest-hissa
COPY itest/check.sh /usr/local/bin/hearth-itest-check
COPY itest/entrypoint.sh /usr/local/bin/hearth-itest-init
RUN chmod 0755 /usr/local/bin/hearth-itest-check /usr/local/bin/hearth-itest-init /usr/local/bin/hearth-itest-updrepo

STOPSIGNAL SIGRTMIN+3
CMD ["/usr/local/bin/hearth-itest-init"]
