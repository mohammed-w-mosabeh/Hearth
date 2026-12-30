#!/usr/bin/env bash
# Root integration test for the Hissa and Tabib helpers (docs/specs/
# hissa-tabib.md Phases 1 and 3, SECURITY S26). Run as root, in CI's sudo job or a
# throwaway VM: sudo test/helpers/root.sh bin
#
# It changes nothing outside a temp folder: the helpers run on temp sockets
# and audit logs, the allowed group is the stock "daemon" group (whose
# primary member is the daemon user) and the outsider is "nobody", so no
# group or user is created.
set -euo pipefail

bindir=$(realpath "${1:-bin}")
[ "$(id -u)" = 0 ] || { echo "run as root"; exit 2; }
for t in setpriv systemd-socket-activate getent stat; do
	command -v "$t" >/dev/null || { echo "missing $t"; exit 2; }
done
getent group daemon >/dev/null && getent passwd daemon >/dev/null && getent passwd nobody >/dev/null ||
	{ echo "needs the stock daemon and nobody accounts"; exit 2; }

tmp=$(mktemp -d)
pids=()
cleanup() {
	for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; wait "$p" 2>/dev/null || true; done
	rm -rf "$tmp"
}
trap cleanup EXIT
chmod 0711 "$tmp"
install -m 0755 "$bindir/hearth-netd" "$bindir/hearth-fixd" "$bindir/hearth-helperctl" "$tmp/"

fails=0
pass() { echo "ok   $*"; }
fail() { echo "FAIL $*"; fails=$((fails + 1)); }
as() { local who=$1; shift; setpriv --reuid="$who" --regid="$(id -g "$who")" --init-groups "$@"; }

# --- hearth-netd ---------------------------------------------------------
mkdir -m 0700 "$tmp/netd-state"
"$tmp/hearth-netd" -socket "$tmp/netd.sock" -audit "$tmp/audit.log" -state-dir "$tmp/netd-state" -group daemon 2>"$tmp/netd.log" &
pids+=($!)
for _ in $(seq 50); do [ -S "$tmp/netd.sock" ] && break; sleep 0.1; done

perm=$(stat -c '%U:%G %a' "$tmp/netd.sock")
[ "$perm" = "root:daemon 660" ] && pass "netd socket is $perm" || fail "netd socket is $perm, want root:daemon 660"

out=$(as daemon "$tmp/hearth-helperctl" -socket "$tmp/netd.sock" netd Ping 2>&1) &&
	grep -q '"helper": *"netd"' <<<"$out" && pass "group member gets Ping" || fail "group member Ping: $out"

out=$(as nobody "$tmp/hearth-helperctl" -socket "$tmp/netd.sock" netd Ping 2>&1) &&
	fail "outsider reached netd: $out" || {
	grep -q ': not_permitted:' <<<"$out" && pass "outsider stopped by socket mode" || fail "outsider: $out"
}

# Second layer: with the file mode opened up, SO_PEERCRED still refuses.
chmod 0666 "$tmp/netd.sock"
out=$(as nobody "$tmp/hearth-helperctl" -socket "$tmp/netd.sock" netd Ping 2>&1) &&
	fail "outsider passed the peer check: $out" || {
	grep -q ': not_permitted:' <<<"$out" && pass "outsider stopped by SO_PEERCRED" || fail "outsider peer check: $out"
}
chmod 0660 "$tmp/netd.sock"

out=$(as daemon "$tmp/hearth-helperctl" -socket "$tmp/netd.sock" netd Reboot 2>&1) &&
	fail "unknown command answered: $out" || {
	grep -q ': unknown_command:' <<<"$out" && pass "closed dispatch: Reboot is unknown_command" || fail "Reboot: $out"
}

daemon_uid=$(id -u daemon)
nobody_uid=$(id -u nobody)
grep -q "\"peer_uid\":$daemon_uid,\"peer_pid\":[1-9][0-9]*,\"cmd\":\"Ping\",\"ok\":true" "$tmp/audit.log" &&
	pass "audit records the member's Ping with uid and pid" || fail "audit lacks the member's Ping"
grep -q "\"peer_uid\":$nobody_uid,.*\"error_code\":\"not_permitted\"" "$tmp/audit.log" &&
	pass "audit records the refused outsider" || fail "audit lacks the refused outsider"
grep -q '"cmd":"Reboot".*"error_code":"unknown_command"' "$tmp/audit.log" &&
	pass "audit records the unknown command" || fail "audit lacks the unknown command"
mode=$(stat -c '%a' "$tmp/audit.log")
[ "$mode" = 640 ] && pass "audit log is 0640" || fail "audit log is $mode, want 0640"

# --- hearth-fixd: socket-activated, gone after its idle time ------------
systemd-socket-activate -l "$tmp/fixd.sock" "$tmp/hearth-fixd" -audit "$tmp/audit.log" -idle 2s 2>"$tmp/fixd.log" &
sa=$!
pids+=("$sa")
for _ in $(seq 50); do [ -S "$tmp/fixd.sock" ] && break; sleep 0.1; done
sleep 0.5
comm=$(cat "/proc/$sa/comm")
[ "$comm" != hearth-fixd ] && pass "fixd not started before the first call ($comm)" || fail "fixd ran before any call"

out=$("$tmp/hearth-helperctl" -socket "$tmp/fixd.sock" fixd Ping 2>&1) &&
	grep -q '"helper": *"fixd"' <<<"$out" && pass "fixd answers Ping on activation" || fail "fixd Ping: $out"
comm=$(cat "/proc/$sa/comm" 2>/dev/null || echo gone)
[ "$comm" = hearth-fixd ] && pass "fixd is running after the call" || fail "fixd after call: $comm"

for _ in $(seq 60); do kill -0 "$sa" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$sa" 2>/dev/null; then
	fail "fixd still running 6 s after a 2 s idle time"
else
	wait "$sa" && pass "fixd exited after its idle time" || fail "fixd exited with $?"
fi

# --- Tabib's probes over the socket, on an example tree and on this machine
probes="brightness camera touchpad fingerprint wireless battery drivers firmware"
trees=$(realpath "$(dirname "$0")/../../internal/helper/fixd/testdata/sysroots")
mkdir -m 0700 "$tmp/tabib"
for root in "$trees/example-laptop-healthy" /; do
	rm -f "$tmp/fixd.sock"
	systemd-socket-activate -l "$tmp/fixd.sock" "$tmp/hearth-fixd" -audit "$tmp/audit.log" -idle 2s \
		-state-dir "$tmp/tabib" -sysroot "$root" 2>"$tmp/fixd.log" &
	sa=$!
	pids+=("$sa")
	for _ in $(seq 50); do [ -S "$tmp/fixd.sock" ] && break; sleep 0.1; done
	out=$("$tmp/hearth-helperctl" -socket "$tmp/fixd.sock" fixd GetMachine 2>&1) &&
		grep -q '"machine_hash": *"[0-9a-f]\{64\}"' <<<"$out" && pass "GetMachine on $root" || fail "GetMachine on $root: $out"
	for k in $probes; do
		out=$("$tmp/hearth-helperctl" -timeout 40s -socket "$tmp/fixd.sock" fixd RunProbe "{\"probe\":\"$k\"}" 2>&1) || true
		st=$(sed -n 's/.*"status": *"\([a-z_]*\)".*/\1/p' <<<"$out" | head -1)
		if [ -z "$st" ] || ! grep -q '"code"' <<<"$out"; then
			fail "$k on $root: $out"
		elif [ "$root" != / ] && [ "$st" != pass ]; then
			fail "$k on the healthy example: $st"
		else
			pass "$k on $root: $st"
		fi
	done
	for _ in $(seq 60); do kill -0 "$sa" 2>/dev/null || break; sleep 0.1; done
	if kill -0 "$sa" 2>/dev/null; then fail "fixd still running after a full run"; else pass "fixd exited after a full run on $root"; fi
done
out=$(stat -c '%a %U %s' "$tmp/tabib/salt")
[ "$out" = "600 root 32" ] && pass "salt is 0600 root" || fail "salt is $out"
grep -q '"cmd":"RunProbe","args":{"probe":"camera"},"ok":true' "$tmp/audit.log" &&
	pass "audit records each probe" || fail "audit lacks the probes"

echo
if [ "$fails" -gt 0 ]; then
	echo "$fails check(s) failed. netd log:"; cat "$tmp/netd.log"; echo "fixd log:"; cat "$tmp/fixd.log"
	exit 1
fi
echo "all helper root checks passed"
