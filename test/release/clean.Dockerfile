# A fresh Debian 13 with nothing but systemd, and Hearth installed from its
# package the way a user does it: apt brings what it needs. Never used on the
# host. Build context: a folder with hearth.deb, clean-check.sh and
# the start script of `make itest`.
ARG BASE=debian:13@sha256:4c25275446ca371766b8b093c696782eabce06263fccacb8d5d813b3dc44b308
FROM ${BASE}

ENV container=docker DEBIAN_FRONTEND=noninteractive

# curl and jq are the check's own tools.
RUN apt-get update \
 && apt-get install -y --no-install-recommends systemd systemd-sysv dbus-user-session libpam-systemd curl jq

RUN systemctl mask \
      systemd-firstboot.service systemd-udevd.service systemd-udev-trigger.service \
      getty.target console-getty.service systemd-remount-fs.service \
      dev-hugepages.mount sys-fs-fuse-connections.mount

RUN useradd --create-home --uid 1000 --shell /bin/bash tester \
 && mkdir -p /var/lib/systemd/linger \
 && touch /var/lib/systemd/linger/tester

COPY hearth.deb clean-check.sh entrypoint.sh /root/
RUN apt-get install -y --no-install-recommends /root/hearth.deb

STOPSIGNAL SIGRTMIN+3
CMD ["bash", "/root/entrypoint.sh"]
