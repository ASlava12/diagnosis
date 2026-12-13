# Connecting MCP clients

Use one key per client. Prefer a Linux-only key unless you need container diagnostics. The [local admin CLI](security.md#local-key-administration) creates credentials and lists their scopes. The caller needs the original token. The hashes in keys.txt cannot authenticate a client.

## Connect over a local tunnel

For a managed installation, forward local TCP port 18443 to loopback port 8443 on the diagnostic host. Use an account authorized for port forwarding. Keep the tunnel running.

```sh
ssh -N -o ExitOnForwardFailure=yes -L 127.0.0.1:18443:127.0.0.1:8443 user@your-host
```

On the workstation, use a private copy of the token file. Start your client from the same environment. Avoid printing the token or putting it in configuration files, command arguments or chat. Environment variables can be inherited by child processes. Only use a trusted client and workspace.

```sh
export DIAGNOSIS_TOKEN="$(cat "$HOME/.config/diagnosis/your-host.key")"
curl -fsS http://127.0.0.1:18443/healthz
python3 examples/clients/check.py
```

The health endpoint is public. The [Python example](../examples/clients/check.py) checks authenticated initialization, tool discovery, read-only annotations, health and a memory-pressure scenario, then closes the session. It uses only the standard library and prints no metric payloads. The endpoint is fixed to loopback. A manually started binary defaults to port 8080, so adapt the remote side of the tunnel in that case.

## Client configuration

Merge the example entry with existing settings. Each uses Streamable HTTP at `http://127.0.0.1:18443/mcp`. Restart the client after setting its environment. In remote workspaces the tunnel must be reachable from the process opening the MCP connection.

| Client | Where to configure | Check |
| --- | --- | --- |
| [Codex](https://developers.openai.com/codex/mcp/) | Merge [codex.toml](../examples/clients/codex.toml) into `~/.codex/config.toml`. | Run `codex mcp get diagnosis` to check the URL and token variable, then use `/mcp` in Codex. |
| [Claude Code](https://code.claude.com/docs/en/mcp) | Merge [claude.json](../examples/clients/claude.json) into the project’s `.mcp.json`. Approve the project server when prompted. | Run `/mcp` and inspect Diagnosis. |
| [Cursor](https://cursor.com/docs/context/mcp) | Merge [cursor.json](../examples/clients/cursor.json) into `.cursor/mcp.json`. | Enable the server in MCP settings and refresh its tools. |
| [VS Code](https://code.visualstudio.com/docs/agent-customization/migrate-customizations) | Merge [vscode.json](../examples/clients/vscode.json) into `.vscode/mcp.json`. The environment reference uses VS Code syntax. | Run **MCP: List Servers** and start Diagnosis. |
| [Open WebUI](https://docs.openwebui.com/features/tools/mcp/) | As administrator open Settings → Integrations. Add a tool server of type MCP (Streamable HTTP). Choose Bearer and enter the raw token. | Limit access to authorized users and enable the server for the chat. |

Open WebUI sends its configured Bearer key for every user authorized to use that server. Use a separate restricted key. If the backend runs in a container, its loopback belongs to that container. Place the tunnel in the same network namespace or use a private, authenticated TLS endpoint reachable from the backend. Avoid exposing plaintext MCP on the LAN.

## First query

Ask the client to list available metrics and summarize memory pressure, including missing checks. The [agent instructions template](../examples/clients/AGENTS.md) has more scenarios. In Full mode call `diagnose_host`. In Compact mode use `get_metrics` with the following arguments.

```json
{"name":"diagnose_host","args":{"scenario":"memory_pressure","only_problems":true}}
```

## Troubleshooting

- HTTP 401 means the request reached the server without an accepted key. Check client environment inheritance, key scope and whether key changes were applied. Never paste the token into chat.
- If the session is lost after rotation, reconnect and refresh the tool list. New sessions must use the current key.
- HTTP 429 indicates a request or concurrency limit. Reduce parallel calls and honor Retry-After when present.
- A missing optional tool can reflect the key scope, mode, unavailable executable, changed utility hash or stale snapshot. Check the MCP tool list in Full mode or `discover_metrics` in Compact mode, then review [collector setup](hardware.md). Treat unavailable readings as unknown.
- For a generic MCP client use Streamable HTTP with a Bearer header on every request. Legacy SSE at `/sse` requires `DIAG_TRANSPORT=sse` or `both`. Use the same key on the event stream and message requests.
