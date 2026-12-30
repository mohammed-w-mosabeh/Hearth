#!/usr/bin/env bash
# Regenerates docs/design/fusha from invented data: the pictures of the Disk
# space page (test/e2e/design/fusha.mjs, which also runs axe on each) and the
# short film of a cleanup (fusha-tour.mjs); and .github/social-preview.png. Needs the web and e2e packages, a
# Chromium (BROWSER) and ffmpeg.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
port=5199
out=docs/design/fusha
command -v ffmpeg >/dev/null || { (cd test/e2e && node design/social.mjs "../../$out/map.dark.ltr.jpg" ../../.github/social-preview.png)
echo "fusha-gif: ffmpeg is not installed" >&2; exit 1; }

(cd web && exec npx vite --port "$port" --strictPort >/dev/null 2>&1) &
vite=$!
tmp=$(mktemp -d)
trap 'kill "$vite" 2>/dev/null || true; rm -rf "$tmp"' EXIT
for _ in $(seq 1 60); do
	curl -s -o /dev/null "http://127.0.0.1:$port/" && break
	sleep 0.5
done

export DESIGN_URL=http://127.0.0.1:$port
(cd test/e2e && node design/fusha.mjs "$tmp/screens" && node design/fusha-tour.mjs "$tmp/tour")
# One palette for the whole film, and no dithering: flat colours stay flat.
ffmpeg -loglevel error -y -f concat -i "$tmp/tour/frames.txt" -map_metadata -1 \
	-vf "scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=96:stats_mode=full[p];[b][p]paletteuse=dither=none:diff_mode=rectangle" \
	-fps_mode vfr "$tmp/tour.gif"
rm -f "$out"/*.jpg "$out"/*.gif
cp "$tmp"/screens/*.jpg "$out"/
cp "$tmp/tour.gif" "$out/cleanup.gif"
echo "fusha-gif: $(find "$out" -name '*.jpg' | wc -l) pictures and a film of $(stat -c %s "$out/cleanup.gif") bytes in $out"
