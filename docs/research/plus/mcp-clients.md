# MCP clients

Checked 2026-12-23, server at `http://127.0.0.1:7380/mcp`, command `hearth mcp`. "Read" and "Search" as in `facts.md`. Tried with the real program (`test/mcp/run.sh`, 2026-12-24): Claude Code, Codex, Gemini CLI and ollmcp. The others are from documentation only.

| Client | Where on Linux | Local command | HTTP with a token | Source |
|---|---|---|---|---|
| Claude Code | `~/.claude.json` or `.mcp.json` | `claude mcp add --transport stdio hearth -- hearth mcp` | `claude mcp add --transport http hearth URL --header "Authorization: Bearer …"`; an entry with `url` needs `type` | Read: [docs](https://code.claude.com/docs/en/mcp) |
| Claude Desktop | `~/.config/Claude/claude_desktop_config.json` | `mcpServers`, `command` with a full path, `args` | Not through this file | Search: [docs](https://modelcontextprotocol.io/docs/2026-07-28/develop/connect-local-servers) |
| Codex | `~/.codex/config.toml` | `[mcp_servers.hearth]`, `command`, `args` | `url` and `bearer_token_env_var` | Search: [docs](https://developers.openai.com/codex/mcp) |
| Gemini CLI | `~/.gemini/settings.json` | `mcpServers`, `command`, `args` | `httpUrl` and `headers`; `url` would mean the old SSE | Read: [docs](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md) |
| Cursor | `~/.cursor/mcp.json` | `mcpServers`, `command`, `args` | `url` and `headers`; users report trouble with `${env:NAME}` there | Search: [docs](https://cursor.com/docs/context/mcp) |
| VS Code | `.vscode/mcp.json` or the user profile | `servers`, `type: stdio` | `type: http`, `url`, `headers`, with `inputs` for the token | Search: [docs](https://code.visualstudio.com/docs/agents/reference/mcp-configuration) |
| LM Studio | `~/.lmstudio/mcp.json` | `mcpServers`, `command`, `args` | `url` and `headers` | Search: [docs](https://lmstudio.ai/docs/app/mcp) |
| Open WebUI | Admin settings, Integrations | Not possible | Type "MCP (Streamable HTTP)", auth "Bearer" | Search: [docs](https://docs.openwebui.com/features/extensibility/mcp) |
| ollmcp, for Ollama | `~/.config/ollmcp/mcp.json` | `ollmcp mcp add hearth -- hearth mcp` | `ollmcp mcp add --transport http hearth URL --header …` | Read: [README](https://github.com/jonigl/mcp-client-for-ollama) |
| ChatGPT on the web | | Not possible | Not possible: it accepts only servers it can reach over the internet. OpenAI has a tunnel for that | Search: several guides, not OpenAI's own page |

The local command is the first choice for every client that can do it: the token stays in Hearth's own 0600 file and appears in no other program's configuration.

Open WebUI in a container: 127.0.0.1 there is the container itself. `host.docker.internal` leads to the bridge address, where Hearth does not listen, so the working setup is Open WebUI with the host's network. The container test proves that a network of its own cannot reach Hearth.
