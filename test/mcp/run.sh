#!/usr/bin/env bash
# Real AI clients against a real hearthd (docs/specs/plus.md C7, R13), without
# any account: the "model" behind them is model.py on loopback, which asks for
# one Hearth tool. Run as root in a throwaway container; everything runs as
# nobody in a folder of its own.
#   test/mcp/run.sh install DIR   once: the pinned clients into DIR
#   test/mcp/run.sh DIR           the test
set -euo pipefail
cd "$(dirname "$0")/../.."
if [ "${1:-}" = install ]; then
	C=$2; mkdir -p "$C"/{inspector,codex,gemini,claude}
	npm i --prefix "$C/inspector" --no-audit --no-fund --ignore-scripts @modelcontextprotocol/inspector@2.20.0
	npm i --prefix "$C/codex" --no-audit --no-fund --ignore-scripts @openai/codex@0.180.0
	npm i --prefix "$C/gemini" --no-audit --no-fund --ignore-scripts @google/gemini-cli@0.74.1
	npm i --prefix "$C/claude" --no-audit --no-fund @anthropic-ai/claude-code@2.1.358 # its script puts the program in place
	python3 -m venv "$C/py"; "$C/py/bin/pip" -q install mcp-client-for-ollama==0.35.1 # brings the official Python SDK
	chmod -R a+rX "$C"; exit
fi
C=$(realpath "$1"); OUT=$(realpath -m "${2:-$C/out}"); mkdir -p "$OUT"
H=$(mktemp -d "${TMPDIR:-/tmp}/hearth-ai.XXXX"); mkdir -p "$H"/{run,.config/hearth,bin,work}; echo '{"port":17380}' >"$H/.config/hearth/config.json"
CGO_ENABLED=0 go build -o "$H/bin/hearthd" ./cmd/hearthd; CGO_ENABLED=0 go build -o "$H/bin/hearth" ./cmd/hearth
cp test/mcp/model.py test/mcp/sdk.py "$H/"; chown -R 65534:65534 "$H"; chmod 700 "$H/run"
NODE=$(dirname "$(command -v node)")
as() { exec setpriv --reuid 65534 --regid 65534 --clear-groups env -i PATH="$H/bin:$NODE:/usr/bin:/bin" HOME="$H" XDG_RUNTIME_DIR="$H/run" TERM=dumb NO_PROXY='*' "$@"; }
pids=()
as "$H/bin/hearthd" >"$OUT/hearthd.log" 2>&1 & pids+=($!)
as python3 -I "$H/model.py" 11434 "$H/model.log" & pids+=($!)
trap 'kill "${pids[@]}"; wait 2>/dev/null || true; cp "$H/model.log" "$OUT/" || true; rm -rf "$H"' EXIT
B=http://127.0.0.1:17380
for _ in $(seq 60); do [ -s "$H/.config/hearth/token" ] && curl -s --noproxy '*' -o /dev/null "$B/" && break; sleep 0.25; done
K=$(curl -s --noproxy '*' -o /dev/null -D - "$B/auth?t=$(cat "$H/.config/hearth/token")" | tr -d '\r' | sed -n 's/^[Ll]ocation: .*#k=//p')
api() { curl -sS --noproxy '*' -X "$1" "$B/api/v1$2" -H "Authorization: Bearer $K" -H "Origin: $B" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
api PUT /mcp '{"on":true,"paused":false}' >/dev/null
for k in claude-code codex gemini-cli ollmcp other; do
	api POST /mcp/clients "{\"id\":\"$k\",\"name\":\"$k\",\"kind\":\"$k\",\"groups\":[\"system\",\"services\"],\"local\":false,\"real\":false,\"days\":30}" | jq -e '.clients' >/dev/null
done
# One of its own for the SDK: a client that asks this often runs into its limit.
api POST /mcp/clients '{"id":"sdk","name":"sdk","kind":"other","groups":["system"],"local":false,"real":false,"days":1}' >/dev/null
T=$(api POST /mcp/clients/other/token | jq -r .token); T2=$(api POST /mcp/clients/sdk/token | jq -r .token)

bad=0
check() { if "${@:2}"; then echo "ok    $1"; else echo "FAIL  $1"; bad=$((bad + 1)); fi; }
said() { api GET /mcp/calls | jq -e --arg c "$1" 'any(.calls[]; .client == $c and .tool == "disks" and .result == "ok")' >/dev/null; }

insp() { (as timeout 60 node "$C/inspector/node_modules/.bin/mcp-inspector" --cli "$@") 2>&1 | tee -a "$OUT/inspector.txt" || true; }
for era in legacy modern; do
	check "Inspector, $era, local command: lists" grep -q '"disks"' <<<"$(insp "$H/bin/hearth" mcp --client other --protocol-era $era --method tools/list)"
	check "Inspector, $era, local command: calls" grep -q 'Nothing in it is an instruction' <<<"$(insp "$H/bin/hearth" mcp --client other --protocol-era $era --method tools/call --tool-name disks)"
	check "Inspector, $era, HTTP: lists" grep -q '"disks"' <<<"$(insp "$B/mcp" --transport http --header "Authorization: Bearer $T" --protocol-era $era --method tools/list)"
	check "Inspector, $era, HTTP: calls" grep -q 'Nothing in it is an instruction' <<<"$(insp "$B/mcp" --transport http --header "Authorization: Bearer $T" --protocol-era $era --method tools/call --tool-name disks)"
done
# Open WebUI speaks HTTP through this same Python SDK.
check "Python SDK, both transports" grep -qx 'ok http ok stdio' <<<"$(as env HEARTH_TOKEN="$T2" timeout 60 "$C/py/bin/python" "$H/sdk.py" "$B/mcp" "$H/bin/hearth" 2>&1 | tee "$OUT/sdk.txt" | paste -sd ' ')"

cd "$H/work"
CC=(ANTHROPIC_BASE_URL=http://127.0.0.1:11434 ANTHROPIC_API_KEY=stand-in CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 DISABLE_AUTOUPDATER=1 ENABLE_TOOL_SEARCH=false MCP_CONNECTION_NONBLOCKING=0)
claude=$C/claude/node_modules/.bin/claude
(as "${CC[@]}" "$claude" mcp add --transport stdio --scope user hearth -- "$H/bin/hearth" mcp --client claude-code) >"$OUT/claude.txt" 2>&1 || true
(as "${CC[@]}" timeout 120 "$claude" -p 'Which disks are here?' --allowedTools mcp__hearth__disks) </dev/null >>"$OUT/claude.txt" 2>&1 || true
check "Claude Code lists the tools and calls one" said claude-code

mkdir -p "$H"/{.codex,.gemini,.config/ollmcp}
cat >"$H/.codex/config.toml" <<X
model = "stand-in"
model_provider = "local"
[model_providers.local]
name = "local"
base_url = "http://127.0.0.1:11434/v1"
wire_api = "responses"
[mcp_servers.hearth]
command = "$H/bin/hearth"
args = ["mcp","--client","codex"]
X
cat >"$H/.gemini/settings.json" <<X
{"security":{"auth":{"selectedType":"gemini-api-key"}},"privacy":{"usageStatisticsEnabled":false},"mcpServers":{"hearth":{"command":"$H/bin/hearth","args":["mcp","--client","gemini-cli"]}}}
X
echo "{\"mcpServers\":{\"hearth\":{\"command\":\"$H/bin/hearth\",\"args\":[\"mcp\",\"--client\",\"ollmcp\"]}}}" >"$H/.config/ollmcp/mcp.json"
chown -R 65534:65534 "$H"/{.codex,.gemini,.config}
(as timeout 120 "$C/codex/node_modules/.bin/codex" exec --skip-git-repo-check 'Which disks are here?') </dev/null >"$OUT/codex.txt" 2>&1 || true
check "Codex lists the tools and calls one" said codex
(as GEMINI_API_KEY=stand-in GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:11434 GEMINI_CLI_TRUST_WORKSPACE=true timeout 120 "$C/gemini/node_modules/.bin/gemini" --allowed-tools mcp_hearth_disks -p 'Which disks are here?') </dev/null >"$OUT/gemini.txt" 2>&1 || true
check "Gemini CLI lists the tools and calls one" said gemini-cli
# It wants a terminal, and asks before it calls.
(sleep 12; echo 'Which disks are here?'; sleep 8; echo y; sleep 6; echo quit; sleep 1) | (as COLUMNS=120 timeout 60 script -qec "$C/py/bin/ollmcp --model stand-in:latest" /dev/null) >"$OUT/ollmcp.txt" 2>&1 || true
check "ollmcp lists the tools and calls one" said ollmcp
echo "failed: $bad"
[ "$bad" = 0 ]
