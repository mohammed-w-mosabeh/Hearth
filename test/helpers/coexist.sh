#!/usr/bin/env bash
# Hissa beside a real ufw and a real Docker daemon (docs/specs/hissa-tabib.md
# Phase 4 tests). Root only, in a throwaway machine: CI's helpers-root job.
# Everything runs in two new network namespaces and a mount namespace with
# its own copy of ufw's files, with a Docker daemon of its own, so the
# host's firewall and Docker are never touched.
#   sudo test/helpers/coexist.sh path/to/netd-netns.test
set -euo pipefail

[ "$(id -u)" = 0 ] || { echo "run as root"; exit 2; }
for t in ip nsenter unshare ufw iptables-save dockerd docker tar; do
	command -v "$t" >/dev/null || { echo "missing $t"; exit 2; }
done
bin=$(realpath "$1")

if [ -z "${HISSA_COEXIST_TMP:-}" ]; then
	tmp=$(mktemp -d)
	cleanup() {
		for p in "$tmp"/*.pid; do
			if [ -s "$p" ]; then kill "$(cat "$p")" 2>/dev/null || true; fi
		done
		for _ in $(seq 50); do [ -e "$tmp/docker.pid" ] || break; sleep 0.1; done
		ip netns del hissa-host 2>/dev/null || true
		ip netns del hissa-peer 2>/dev/null || true
		rm -rf "$tmp"
	}
	trap cleanup EXIT
	ip netns add hissa-host
	ip netns add hissa-peer
	ip link add hissa0 netns hissa-host type veth peer name hissa1 netns hissa-peer
	ip -n hissa-host addr add 10.77.0.1/24 dev hissa0
	ip -n hissa-peer addr add 10.77.0.2/24 dev hissa1
	for ns in hissa-host hissa-peer; do ip -n "$ns" link set lo up; done
	ip -n hissa-host link set hissa0 up
	ip -n hissa-peer link set hissa1 up
	nsenter --net=/run/netns/hissa-host unshare --mount --propagation private \
		env HISSA_COEXIST_TMP="$tmp" HISSA_IFACE=hissa0 HISSA_PEER_NETNS=/run/netns/hissa-peer "$0" "$bin"
	exit
fi

tmp=$HISSA_COEXIST_TMP
for d in /etc/ufw /etc/default; do
	cp -a "$d" "$tmp/${d##*/}"
	mount --bind "$tmp/${d##*/}" "$d"
done
ufw --force reset >/dev/null
ufw default deny incoming >/dev/null
ufw default allow outgoing >/dev/null
ufw --force enable >/dev/null

export DOCKER_HOST=unix://$tmp/docker.sock
# The system's containerd is outside this mount namespace and cannot see its
# mounts. With its socket hidden, dockerd starts a containerd of its own here.
mkdir -p /run/containerd
mount -t tmpfs tmpfs /run/containerd
dockerd --data-root "$tmp/docker" --exec-root "$tmp/docker-exec" -H "$DOCKER_HOST" --pidfile "$tmp/docker.pid" \
	--bip 172.31.77.1/24 >"$tmp/dockerd.log" 2>&1 &
for _ in $(seq 60); do docker info >/dev/null 2>&1 && break; sleep 0.5; done
docker info >/dev/null 2>&1 || { tail -20 "$tmp/dockerd.log"; exit 1; }
cp "$bin" "$tmp/netd.test"
tar -C "$tmp" -c netd.test | docker import - hissa-probe >/dev/null

HISSA_PEER_READY=$tmp/peer.ready "$bin" -test.run '^TestPeer$' -test.count=1 >"$tmp/peer.log" 2>&1 &
echo $! >"$tmp/peer.pid"
for _ in $(seq 100); do [ -s "$tmp/peer.ready" ] && break; sleep 0.05; done
[ -s "$tmp/peer.ready" ] || { cat "$tmp/peer.log"; exit 1; }

reach() { # host yes|no, containers yes|no
	HISSA_REACH=$1 "$bin" -test.run '^TestReach$' -test.count=1 >"$tmp/reach.log" 2>&1 || { echo "FAIL host, wanted $1"; cat "$tmp/reach.log"; exit 1; }
	docker run --rm -e HISSA_REACH="$2" hissa-probe /netd.test -test.run '^TestReach$' -test.count=1 >"$tmp/reach.log" 2>&1 ||
		{ echo "FAIL container, wanted $2"; cat "$tmp/reach.log"; exit 1; }
}
rules() { iptables-save | grep -v '^#' | sed 's/\[[0-9:]*\]//'; ip6tables-save | grep -v '^#' | sed 's/\[[0-9:]*\]//'; }
hold() { # which bucket stays allowed: the table is there until release
	rm -f "$tmp/ready"
	HISSA_HOLD=open HISSA_ALLOW=$1 HISSA_READY=$tmp/ready "$bin" -test.run '^TestHold$' -test.count=1 >"$tmp/hold.log" 2>&1 &
	holder=$!
	echo $holder >"$tmp/hold.pid"
	for _ in $(seq 100); do [ -s "$tmp/ready" ] && break; sleep 0.05; done
	[ -s "$tmp/ready" ] || { cat "$tmp/hold.log"; exit 1; }
}
release() { kill -KILL "$holder"; wait "$holder" 2>/dev/null || true; rm -f "$tmp/hold.pid"; }

reach yes yes
rules >"$tmp/before"
grep -q 'ufw-user-output' "$tmp/before" && grep -q 'DOCKER' "$tmp/before" || { echo "ufw or Docker has no rules"; exit 1; }
hold host; reach yes no; release
echo "ok   host allowed, containers blocked"
hold containers; reach no yes; release
echo "ok   host blocked, containers allowed"
reach yes yes
rules >"$tmp/after"
cmp "$tmp/before" "$tmp/after"
echo "ok   ufw's and Docker's rules are unchanged"
ufw deny out 7777/tcp >/dev/null
hold all; reach no yes; release
echo "ok   ufw's own deny beats Hissa's allow"
