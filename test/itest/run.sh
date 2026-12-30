#!/usr/bin/env bash
# Host side of `make itest`: boot a throwaway Debian 13 + systemd container,
# install the .deb, run the checks, purge. The container is --rm.
set -euo pipefail

usage="usage: run.sh path/to/hearth.deb path/to/fakedocker path/to/brokerprobe path/to/termprobe path/to/fakeportal path/to/tailnet-programs"
deb=${1:?$usage}
fakedocker=${2:?$usage}
probe=${3:?$usage}
termprobe=${4:?$usage}
fakeportal=${5:?$usage}
tailnet=${6:?$usage}
here=$(cd "$(dirname "$0")" && pwd)
image=hearth-itest:debian13
name=hearth-itest-$$

docker build --quiet --tag "$image" --file "$here/Dockerfile" "$here/.." >/dev/null

# systemd needs its own cgroup namespace, tmpfs /run, and to mount
# namespaces for the unit sandbox. No host paths are mounted. DAC_READ_SEARCH
# is not in Docker's default set, and hearth-pathcheck@ needs it to resolve a
# bind under a 0700 home, as on a real host.
# /vol is an anonymous volume, removed with the container: Fusha's whole-disk
# scan needs a mount with a real file system, which / (overlay) is not.
docker run --detach --rm --name "$name" \
	--cgroupns=private \
	--volume /vol \
	--volume /home/itest-disk \
	--tmpfs /run --tmpfs /run/lock \
	--cap-add SYS_ADMIN \
	--cap-add SYS_PTRACE \
	--cap-add NET_ADMIN \
	--cap-add DAC_READ_SEARCH \
	--security-opt seccomp=unconfined \
	--security-opt apparmor=unconfined \
	"$image" >/dev/null
trap 'docker stop --time 5 "$name" >/dev/null 2>&1 || true' EXIT

for _ in $(seq 100); do
	docker exec "$name" test -S /run/systemd/private 2>/dev/null && break
	sleep 0.2
done
state=$(docker exec "$name" timeout 90 systemctl is-system-running --wait || true)
echo "container systemd: $state"
case $state in running | degraded) ;; *)
	docker exec "$name" systemctl --failed --no-pager || true
	exit 1
	;;
esac

docker cp "$deb" "$name:/root/hearth.deb"
docker cp "$fakedocker" "$name:/root/fakedocker"
docker cp "$probe" "$name:/usr/local/bin/hearth-brokerprobe" # run by the test user
docker cp "$termprobe" "$name:/usr/local/bin/hearth-termprobe"
docker cp "$fakeportal" "$name:/usr/local/bin/hearth-fakeportal"
docker cp "$tailnet" "$name:/root/tailnet"
docker exec --env HEARTH_VERSION="$("$here/../../scripts/version.sh")" "$name" hearth-itest-check /root/hearth.deb
# The recovery kit, in a container that never had Hearth.
kit=$(mktemp -d)
trap 'docker stop --time 5 "$name" >/dev/null 2>&1 || true; rm -rf -- "$kit"' EXIT
docker cp "$name:/root/kit-out" "$kit/kit-out" >/dev/null
# shellcheck disable=SC2086
"$here/kit.sh" "$kit/kit-out" ${KIT_DOCKER:-}
