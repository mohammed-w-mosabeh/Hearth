#!/usr/bin/env bash
# Resource check for an idle hearth-netd (docs/specs/hissa-tabib.md 5.5, a
# release blocker): RSS under 15 MB and 0% CPU over a 60 s sample. It runs
# the binary unprivileged on a throwaway socket, audit log and state
# directory, answers one Ping and one GetStatus so the server and daemon
# paths have run, then samples /proc once a second. Unprivileged it cannot
# install a table, so this measures the unmetered state: it waits on
# NetworkManager's signals with no timer.
# "0%" means under 0.05%, so it prints as 0.0%: one 10 ms scheduler tick in
# 60 s (the Go runtime's own housekeeping) passes, a polling loop does not.
set -euo pipefail

bin=${1:-bin/hearth-netd}
ctl=${2:-bin/hearth-helperctl}
seconds=${BENCH_SECONDS:-60}
settle=${BENCH_SETTLE:-5}
max_rss_kb=${BENCH_MAX_RSS_KB:-15360} # 15 MB
max_cpu_pct=${BENCH_MAX_CPU_PCT:-0.05}

tmp=$(mktemp -d)
pid=
cleanup() {
	if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
	rm -rf "$tmp"
}
trap cleanup EXIT

group=$(id -gn)
mkdir -m 0700 "$tmp/state"
"$bin" -socket "$tmp/netd.sock" -audit "$tmp/audit.log" -state-dir "$tmp/state" -group "$group" 2>"$tmp/log" &
pid=$!

for _ in $(seq 50); do
	[ -S "$tmp/netd.sock" ] && break
	sleep 0.1
done
"$ctl" -socket "$tmp/netd.sock" netd Ping >/dev/null || {
	echo "hearth-netd did not answer Ping:"
	cat "$tmp/log"
	exit 1
}
"$ctl" -socket "$tmp/netd.sock" netd GetStatus >/dev/null || {
	echo "hearth-netd did not answer GetStatus:"
	cat "$tmp/log"
	exit 1
}

sleep "$settle"
hz=$(getconf CLK_TCK)
ticks() { awk '{print $14 + $15}' "/proc/$pid/stat"; }
start=$(ticks)
peak=0
for _ in $(seq "$seconds"); do
	kill -0 "$pid" 2>/dev/null || {
		echo "hearth-netd exited:"
		cat "$tmp/log"
		exit 1
	}
	rss=$(awk '/^VmRSS:/ {print $2}' "/proc/$pid/status")
	[ "$rss" -gt "$peak" ] && peak=$rss
	sleep 1
done
used=$(($(ticks) - start))
cpu=$(awk -v t="$used" -v hz="$hz" -v s="$seconds" 'BEGIN { printf "%.3f", 100 * t / hz / s }')

printf 'hearth-netd idle over %ss: peak RSS %s kB (max %s), CPU %s%% (%s ticks; max %s%%)\n' \
	"$seconds" "$peak" "$max_rss_kb" "$cpu" "$used" "$max_cpu_pct"
fail=0
[ "$peak" -le "$max_rss_kb" ] || { echo "FAIL: RSS over budget"; fail=1; }
awk -v c="$cpu" -v m="$max_cpu_pct" 'BEGIN { exit !(c < m) }' || { echo "FAIL: CPU over budget"; fail=1; }
exit "$fail"
