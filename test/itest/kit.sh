#!/usr/bin/env bash
# The recovery kit on a machine without Hearth (docs/specs/plus.md C4): takes
# the backup and the kit that proof.sh left in the test container, and types
# the kit's own commands in a fresh Debian 13. Only what the kit says is used.
#   test/itest/kit.sh DIR [docker run/build option]...   (DIR as proof.sh made it)
set -euo pipefail
dir=${1:?usage: kit.sh DIR [docker option]...}
shift
image=${KIT_IMAGE:-debian:13@sha256:4c25275446ca371766b8b093c696782eabce06263fccacb8d5d813b3dc44b308}
name=hearth-kit-$$
docker run --detach --rm --name "$name" "$@" "$image" sleep 1200 >/dev/null
trap 'docker stop --time 2 "$name" >/dev/null 2>&1 || true' EXIT
docker cp "$dir" "$name:/kit-out" >/dev/null
docker exec -i "$name" bash -s <<'IN'
set -euo pipefail
umask 022 # whatever Docker was started with
[ ! -e /usr/bin/hearthd ] && [ ! -e /usr/bin/restic ]
export DEBIAN_FRONTEND=noninteractive
apt-get -qq update; apt-get -yqq install --no-install-recommends sudo >/dev/null 2>&1
useradd -m someone; echo 'someone ALL=(ALL) NOPASSWD:ALL' >/etc/sudoers.d/someone
mkdir -p /srv/fb; cp -r /kit-out/repo /srv/fb/proof; chown -R someone: /srv/fb
grep -E '^ *(sudo apt install|restic|read|export) ' /kit-out/kit.txt | sed 's/^ *//' >/tmp/commands
echo "the kit's commands:"; sed 's/^/  /' /tmp/commands
[ "$(wc -l </tmp/commands)" -ge 3 ]
sed -i 's/^sudo apt install /&-y /' /tmp/commands # the user would type y
chmod 644 /kit-out/pw /tmp/commands
# restic asks for the password; the user reads it from the kit.
grep -qF "$(cat /kit-out/pw)" /kit-out/kit.txt
runuser -u someone -- env HOME=/home/someone bash -euc 'cd; while read -r line; do echo "+ $line"; bash -c "$line" </kit-out/pw; done </tmp/commands' 2>&1 | grep -v '^\(Get\|Selecting\|Preparing\|Unpacking\|Setting\|(Reading\)' | tail -n 30
cd "/home/someone/restored$(cat /kit-out/home)"
find . -type f -exec sha256sum {} + | sort | cmp - /kit-out/sums
echo "PASS  the kit's commands brought back all $(wc -l </kit-out/sums) files where there is no Hearth"
IN
