#!/usr/bin/env bash
# Namespace tests for hearth-netd's nftables engine and daemon (docs/specs/
# hissa-tabib.md Phase 2). Root only: CI's helpers-root job, or a throwaway
# VM. Everything happens in two new network namespaces (hissa-host,
# hissa-peer) and a test cgroup, so the host's ruleset and interfaces are
# never touched.
#   sudo test/helpers/netns.sh [path/to/netd.test]
set -euo pipefail

[ "$(id -u)" = 0 ] || { echo "run as root"; exit 2; }
for t in ip nsenter; do command -v "$t" >/dev/null || { echo "missing $t"; exit 2; }; done

bin=${1:-}
tmp=$(mktemp -d)
cleanup() {
	ip netns del hissa-host 2>/dev/null || true
	ip netns del hissa-peer 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT
if [ -z "$bin" ]; then
	bin=$tmp/netd.test
	go test -c -tags netns -o "$bin" ./internal/helper/netd
fi

ip netns add hissa-host
ip netns add hissa-peer
ip link add hissa0 netns hissa-host type veth peer name hissa1 netns hissa-peer
ip -n hissa-host addr add 10.77.0.1/24 dev hissa0
ip -n hissa-peer addr add 10.77.0.2/24 dev hissa1
for ns in hissa-host hissa-peer; do ip -n "$ns" link set lo up; done
ip -n hissa-host link set hissa0 up
ip -n hissa-peer link set hissa1 up

# nsenter, not "ip netns exec": the latter mounts a new /sys, which hides
# the cgroup2 mount the test needs.
inside() {
	nsenter --net=/run/netns/hissa-host env HISSA_IFACE=hissa0 HISSA_PEER_NETNS=/run/netns/hissa-peer "$@"
}
inside "$bin" -test.run '^TestNetns' -test.v -test.count=1

# Killing the daemon (SIGKILL, so none of its code runs): a fail-open
# table goes with its netlink socket, a fail-closed one keeps blocking.
for mode in open closed; do
	rm -f "$tmp/ready"
	# nsenter and env exec in turn, so $! is the test binary itself.
	nsenter --net=/run/netns/hissa-host env HISSA_IFACE=hissa0 HISSA_PEER_NETNS=/run/netns/hissa-peer \
		HISSA_HOLD="$mode" HISSA_READY="$tmp/ready" "$bin" -test.run '^TestHold$' -test.count=1 >"$tmp/hold.log" 2>&1 &
	pid=$!
	for _ in $(seq 100); do [ -s "$tmp/ready" ] && break; sleep 0.05; done
	[ -s "$tmp/ready" ] || { echo "no table to test:"; cat "$tmp/hold.log"; exit 1; }
	kill -KILL "$pid"
	wait "$pid" 2>/dev/null || true
	inside HISSA_HOLD="$mode" "$bin" -test.run '^TestAfterKill$' -test.v -test.count=1
done
