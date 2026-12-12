# Agent Diagnostic MCP

Go MCP server for safe, read-only Linux server diagnostics. It exposes low-level diagnostic tools and a minimal Code Mode DSL so an LLM can compose several read-only checks in one call and receive only the final summary.

## What it does

- Serves MCP over HTTP/SSE, protected by API keys.
- Reads local Linux system data from `/proc` and `/sys`.
- Calls only allow-listed diagnostic binaries for SMART/temperature data: `smartctl`, `nvme`, `hddtemp`, `sensors`, and `df`.
- Runs external commands with explicit argv; no shell is used, so ordinary command injection is not possible.
- Provides `code_mode`, a small JSON DSL for filtering, mapping, foreach and summarizing tool results.
- All tools are read-only. The service does not write to disk.

## Quick start

```bash
go build -o bin/agent-diagnostic ./cmd/agent-diagnostic

export DIAGNOSTIC_API_KEYS='replace-with-a-random-key'
export DIAG_ADDR='127.0.0.1:8443'
export DIAG_DISABLE_LOCALHOST_PROTECTION=true
./bin/agent-diagnostic
```

Health check:

```bash
curl -s http://127.0.0.1:8443/healthz
```

MCP endpoints:

```text
POST/GET http://127.0.0.1:8443/mcp  # Streamable HTTP MCP
GET/POST http://127.0.0.1:8443/sse  # legacy SSE MCP
```

## Authentication

The service requires one of:

```text
Authorization: Bearer <key>
X-API-Key: <key>
```

Keys can come from environment variables and/or a file:

```bash
export DIAGNOSTIC_API_KEYS='key1,key2'
export DIAGNOSTIC_API_KEYS_FILE='/etc/agent-diagnostic/keys.txt'
```

Plain-text file format, one key per line:

```text
key1
key2
```

Hashed file format:

```text
sha256:<64 lowercase hex digits>
```

Generate a hash for a raw key:

```bash
printf 'sha256:%s\n' "$(printf '%s' 'my-secret-key' | sha256sum | awk '{print $1}')" >> /etc/agent-diagnostic/keys.txt
```

JSON key file example: `examples/keys.example.json`.

## Code Mode

`code_mode` accepts JSON like:

```json
{
  "version": 1,
  "steps": [
    {"id": "procs", "call": "list_processes", "args": {"limit": 5, "sort_by": "cpu_percent", "order": "desc"}},
    {"id": "hot", "op": "filter", "source": "#procs.procs", "where": {"cpu_percent": ">=10"}},
    {"id": "summary", "op": "object", "fields": {"hot": "#hot", "memory": "$sum(#procs.procs.rss_kb)"}}
  ],
  "output": "#summary"
}
```

See `docs/code_mode.md` for more examples.

## Environment variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `DIAG_ADDR` | `:8080` | HTTP listen address. |
| `DIAG_MCP_PATH` | `/mcp` | Streamable HTTP MCP path. |
| `DIAG_SSE_PATH` | `/sse` | SSE MCP path. |
| `DIAG_TRANSPORT` | `streamable` | `streamable`, `sse` or `both`. |
| `DIAG_STATELESS` | `false` | Streamable HTTP stateless mode. |
| `DIAGNOSTIC_API_KEYS` | empty | Comma/newline separated keys. |
| `DIAGNOSTIC_API_KEYS_FILE` | empty | Path to `keys.txt`, `keys.json` or comma list. |
| `DIAG_ALLOWED_HOSTS` | empty | Optional exact `Host`/`X-Forwarded-Host` allow list. |
| `DIAG_DISABLE_LOCALHOST_PROTECTION` | `false` | Set true when behind a local nginx/reverse proxy. |
| `DIAG_COMMAND_TIMEOUT` | `5s` | Timeout for allow-listed CLI commands. |
| `DIAG_MAX_OUTPUT_BYTES` | `2097152` | Max command output size. |
| `DIAG_MAX_REQUEST_BODY_BYTES` | `4194304` | Max MCP request body size. |
| `DIAG_MAX_STEPS` | `50` | Max Code Mode steps. |
| `DIAG_MAX_ITERATIONS` | `2000` | Max Code Mode loop/map iterations. |
| `DIAG_MAX_PROCESS_SCAN` | `5000` | Max numeric `/proc` entries scanned by `list_processes`. |
| `DIAG_MAX_CPU_SAMPLE` | `200` | Max processes sampled for CPU usage per request. |
| `DIAG_MAX_RESULT_ITEMS` | `1000` | Max returned array/map items. |
| `DIAG_MAX_JSON_DEPTH` | `30` | Max result depth. |
| `DIAG_TLS_CERT_FILE` | empty | Server certificate (PEM). Enables HTTPS when set together with `DIAG_TLS_KEY_FILE`. |
| `DIAG_TLS_KEY_FILE` | empty | Server private key (PEM). |
| `DIAG_TLS_CLIENT_CA_FILE` | empty | Client CA bundle (PEM). With a server cert this requires and verifies client certificates (mTLS). |
| `DIAG_TLS_MIN_VERSION` | `1.2` | Minimum TLS version: `1.0`, `1.1`, `1.2` or `1.3`. |

## Security notes

- This is a diagnostic wrapper, not a full shell API. It intentionally rejects arbitrary commands.
- Device paths are validated against a narrow `/dev/...` pattern.
- Mount paths passed to `df` are validated and passed as one argv item.
- `/proc` and `/sys` path traversal and symlink escape are rejected by the filesystem guard.
- SMART tools may need elevated privileges. Run the service as root, with the right device permissions, or expose only the checks available to the service user.
- For production, enable TLS: either run the service with `DIAG_TLS_CERT_FILE`/`DIAG_TLS_KEY_FILE` (and `DIAG_TLS_CLIENT_CA_FILE` to require client certificates — mTLS), or put it behind a TLS reverse proxy. Either way, bind to a management interface and use an API key.

## Testing

```bash
go test ./...
GOOS=linux GOARCH=amd64 go build ./...
```

## Linux deployment

Copy the binary and systemd unit:

```bash
GOOS=linux GOARCH=amd64 go build -o dist/agent-diagnostic ./cmd/agent-diagnostic
sudo cp dist/agent-diagnostic /usr/local/bin/agent-diagnostic
sudo cp deploy/systemd/agent-diagnostic.service /etc/systemd/system/
sudo mkdir -p /etc/agent-diagnostic
sudo install -m 0640 /dev/null /etc/agent-diagnostic/env
sudo systemctl daemon-reload
sudo systemctl enable --now agent-diagnostic
```

Write `/etc/agent-diagnostic/env`:

```bash
DIAG_ADDR=127.0.0.1:8443
DIAGNOSTIC_API_KEYS_FILE=/etc/agent-diagnostic/keys.txt
```
