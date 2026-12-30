#!/usr/bin/env bash
# Clean install check: Hearth's package in a fresh Debian 13, then a scan, a
# plan, a hold and a restore with Disk space (clean-check.sh). Nothing of the
# host is mounted.
#   test/release/clean.sh <hearth.deb> [docker build option]...
set -euo pipefail

deb=${1:?usage: clean.sh hearth.deb [docker build option]...}
shift
here=$(cd "$(dirname "$0")" && pwd)
name=hearth-clean-$$
dir=$(mktemp -d)
trap 'docker stop --time 5 "$name" >/dev/null 2>&1 || true; rm -rf -- "$dir"' EXIT
cp "$deb" "$dir/hearth.deb"
cp "$here/clean-check.sh" "$here/../itest/entrypoint.sh" "$dir/"
docker build --quiet "$@" --tag hearth-clean:debian13 --file "$here/clean.Dockerfile" "$dir" >/dev/null
docker run --detach --rm --name "$name" \
	--cgroupns=private \
	--tmpfs /run --tmpfs /run/lock \
	--cap-add SYS_ADMIN \
	--cap-add SYS_PTRACE \
	--cap-add NET_ADMIN \
	--cap-add DAC_READ_SEARCH \
	--security-opt seccomp=unconfined \
	--security-opt apparmor=unconfined \
	hearth-clean:debian13 >/dev/null
for _ in $(seq 100); do
	docker exec "$name" test -S /run/systemd/private 2>/dev/null && break
	sleep 0.2
done
docker exec "$name" timeout 90 systemctl is-system-running --wait >/dev/null || true
docker exec "$name" bash /root/clean-check.sh
