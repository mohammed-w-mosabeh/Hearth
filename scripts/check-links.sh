#!/usr/bin/env bash
# Checks that every relative link and image in the tracked Markdown files
# leads to a file of the repository. Links to the web are not opened.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
bad=0
while IFS= read -r -d '' md; do
	# Code blocks and code spans hold examples, not links.
	while IFS= read -r target; do
		case $target in
		'' | '#'* | *://* | mailto:*) continue ;;
		esac
		path=${target%%#*}
		if [[ $path == /* ]]; then file=.$path; else file=$(dirname "$md")/$path; fi
		if [[ ! -e $file ]]; then
			echo "$md: broken link: $target" >&2
			bad=1
		fi
	done < <(awk '/^[[:space:]]*```/{code=!code; next} !code' "$md" | sed 's/`[^`]*`//g' | grep -oE '\]\([^)[:space:]]+' | sed 's/^](//' || true)
done < <(git ls-files -z --cached --others --exclude-standard -- '*.md')
[[ $bad == 0 ]] && echo "check-links: every relative link leads somewhere"
exit "$bad"
