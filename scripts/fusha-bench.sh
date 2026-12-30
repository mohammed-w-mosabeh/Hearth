#!/usr/bin/env bash
# Fusha's scanner against its budget (docs/specs/fusha.md 1.3): FILES made-up
# files (default 400,000) under 20 s and 200 MB of peak memory, with a total
# within 1% of du's. Everything it makes is in a temporary folder.
set -euo pipefail

bin=$(realpath "${1:-bin/hearthd}")
files=${FILES:-400000}
max_s=${MAX_SECONDS:-20}
max_mb=${MAX_MB:-200}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/home" "$tmp/out"

# A home like a developer's: projects with node_modules, small files in many
# folders, a few large ones and hard links.
python3 -I - "$tmp/home" "$files" <<'PY'
import os, sys
home, left = sys.argv[1], int(sys.argv[2])
p = 0
while left > 0:
    root = f"{home}/code/p{p:03}"
    os.makedirs(root + "/src")
    open(root + "/package.json", "w").close()
    os.mkdir(root + "/.git")
    with open(root + "/src/big.bin", "wb") as f:
        f.write(b"x" * 1_500_000)
    left -= 2
    for d in range(200):
        dir = f"{root}/node_modules/m{d:03}/lib"
        os.makedirs(dir)
        for i in range(20):
            if left <= 0:
                break
            path = f"{dir}/f{i}.js"
            if i == 19:
                os.link(f"{dir}/f0.js", path)
            else:
                fd = os.open(path, os.O_CREAT | os.O_WRONLY, 0o644)
                os.write(fd, b"x" * (100 + 37 * i))
                os.close(fd)
            left -= 1
    p += 1
PY
sync -f "$tmp/home"

printf '{"root":"%s","home":"%s","exclude":[]}' "$tmp/home" "$tmp/home" >"$tmp/out/scan-1.json"
python3 -I - "$bin" "$tmp/out/scan-1.json" "$max_s" "$max_mb" <<'PY'
import json, os, resource, subprocess, sys, time
bin, req, max_s, max_mb = sys.argv[1], sys.argv[2], float(sys.argv[3]), float(sys.argv[4])
root = json.load(open(req))["root"]
start = time.monotonic()
subprocess.run([bin, "fusha-scan", req], check=True)
took = time.monotonic() - start
peak = resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss / 1024
got = json.load(open(req.replace(".json", ".progress")))
du = int(subprocess.run(["du", "--block-size=1", "-s", root], check=True, capture_output=True, text=True).stdout.split()[0])
off = abs(got["bytes"] - du) / du * 100
print(f"{got['files']} files, {took:.1f} s, {peak:.0f} MB peak, {off:.3f}% from du ({got['bytes']} and {du}), snapshot {os.path.getsize(req.replace('.json', '.snap'))} bytes")
bad = [m for m, b in ((f"over {max_s:g} s", took > max_s), (f"over {max_mb:g} MB", peak > max_mb), ("more than 1% from du", off > 1)) if b]
if bad:
    sys.exit("FAIL: " + ", ".join(bad))
PY
