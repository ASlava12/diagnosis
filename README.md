# Agent Diagnostic MCP

Read-only Linux metrics for MCP clients. Version 1.0 requires **Linux amd64 or arm64** with seccomp filtering on all threads. The Ubuntu 12.04 and 14.04 packages select the legacy filter installation method. Build static binaries with Go 1.27.5. On unsupported platforms or if the sandbox cannot be installed, startup fails before listening.

- [Install Ubuntu and Debian DEBs, Rocky Linux and AlmaLinux RPMs, Alpine OpenRC or standalone binaries](docs/install.md)
- [Choose Full or Compact mode, tune history and configure systemd or Docker diagnostics](docs/diagnostics.md)
- [Connect Codex, Claude Code, Cursor, VS Code or Open WebUI](docs/clients.md)
- [MCP API v1 and compatibility](docs/api.md)
- [Download release assets](https://github.com/ASlava12/diagnosis/releases)

**Upgrading external utilities** — The installer records [utility hashes](docs/hardware.md#utility-integrity). Review and refresh them after changing utility packages. A missing or mismatched executable disables the affected tools.

## What clients can do

- Run one of nine fixed [diagnostic scenarios](docs/diagnostics.md#diagnostic-scenarios) with `diagnose_host`. Use `only_problems` for concise findings.
- Query memory, load, uptime, CPU, OS, block devices, disk space, temperatures, processes, filesystems, interfaces and traffic counters.
- Query selected kernel settings by exact name or filter. Call `get_sysctl` without arguments to discover available names.
- Inspect the registry with `list_tools` and combine diagnostics with [Code Mode](docs/code_mode.md).
- Use the [Linux-only key profile](docs/security.md) to exclude Docker-specific diagnostics. Treat results as private. They include process names, users, hostnames, interface names and mount points.

### Changes from 0.1

Removed arbitrary procfs and sysfs reads and listings, DNS lookups, command lines, mount options, MAC addresses and boot IDs. Live temperatures come from sysfs. The MCP binary needs no external utilities or device permissions. The optional [hardware collector](docs/hardware.md) supplies SMART, sensor, CPU, memory and disk metrics. Linux metrics, a small RAM history and health checks work without external commands. Optional diagnostics appear when their sources are available.

`get_disk_usage` returns `mount`, `fstype`, `total_bytes`, `available_bytes` and `used_bytes` from statfs. Supported local mounts are `/`, `/var`, `/home`, `/boot`, `/srv`, `/opt` and `/var/lib` on ext2/3/4, XFS, Btrfs, ZFS, overlay, F2FS or bcachefs. Results reflect the service mount namespace. Hidden mounts, missing sensors and inaccessible processes may be absent.

See [new diagnostics and agent status](docs/diagnostics.md) and [APT, Cosign and upgrade rollback](docs/install.md).

## Managed installation and removal

Use a [DEB, RPM or the standalone installer](docs/install.md) for automatic cleanup. Remove the package with `sudo dpkg -r agent-diagnostic` or `sudo rpm -e agent-diagnostic`. Run `sudo /usr/local/sbin/uninstall-diagnosis` for installations made with `install-diagnosis.sh`. All three methods track generated credentials and service accounts. See [optional confinement policies](docs/security.md) and `get_capabilities` for the running process.

## Manual installation without an ownership record

Build on the workstation. Replace the example SSH target and select the binary matching the host. The following commands create a fresh key and refuse to overwrite existing credentials.

```bash
set -eu
make linux
target=root@your-host
umask 077
mkdir -p "$HOME/.config/diagnosis"
key="$HOME/.config/diagnosis/your-host.key"
(set -C; openssl rand -hex 32 > "$key")
hash=$(tr -d '\n' < "$key" | openssl dgst -sha256 -r | cut -d' ' -f1)
printf 'sha256:%s\n' "$hash" | ssh "$target" 'set -euC; umask 077; install -d -m 700 /etc/agent-diagnostic; cat > /etc/agent-diagnostic/keys.txt'
scp dist/agent-diagnostic-linux-amd64 "$target:/usr/local/bin/agent-diagnostic.new"
scp deploy/systemd/agent-diagnostic.service "$target:/etc/systemd/system/"
ssh "$target" 'set -e; chmod 755 /usr/local/bin/agent-diagnostic.new; mv /usr/local/bin/agent-diagnostic.new /usr/local/bin/agent-diagnostic; systemctl daemon-reload; systemctl enable --now agent-diagnostic'
```

For binary updates, repeat the build and binary copy, replace the binary as above and run `systemctl restart agent-diagnostic`. Keep the key file. The unit uses systemd credentials, a dynamic unprivileged user, private devices, an empty capability set and a read-only system. Optional settings go in `/etc/agent-diagnostic/env`.

## Connect and verify

The unit binds to loopback on port 8443 with plaintext HTTP inside SSH. Start the tunnel on the workstation.

```bash
ssh -N -L 127.0.0.1:18443:127.0.0.1:8443 root@your-host
```

Use Streamable HTTP at `http://127.0.0.1:18443/mcp`. In another terminal, check health and exercise the full MCP session with the key file.

```bash
curl -fsS http://127.0.0.1:18443/healthz
DIAG_SMOKE_KEY_FILE="$HOME/.config/diagnosis/your-host.key" make smoke
```

The smoke test checks authentication, tool discovery, live metrics and rejected operations. It expects at least one supported mount and readable CPU, network, process and kernel counters. It never prints diagnostic payloads.

Set `DIAG_SMOKE_ALL=1` to require the eight optional hardware and performance tools. With the optional collector enabled, set `DIAG_SMOKE_DEVICE=/dev/nvme0n1` alongside the key file to require fresh SMART data directly and via Code Mode, plus at least one lm-sensors channel.

## Isolation

The server installs a seccomp syscall allowlist on all threads. The filter denies program execution, new processes, outgoing connect calls, filesystem modifications and writable opens. The server still needs threads, HTTP sockets and log output. Start it without inherited writable files. Use the supplied systemd unit or a non-root container with a read-only root filesystem, all capabilities dropped and no raw devices or host sockets.

The server allows 10 authenticated HTTP requests per second per key with bursts of 40. Concurrent requests and streams have separate limits of eight by default. Audit logs include tool name, key fingerprint, duration and handler status. Health endpoints are public. Use the SSH tunnel or TLS for remote access.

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

## Environment variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `DIAG_MODE` | `full` | Full or compact tool registration. |
| `DIAG_HISTORY` | `true` | Keep one hour of samples in memory. |
| `DIAG_WARN_PERCENT` | `90` | RAM, space and inode warning threshold. |
| `DIAG_CRITICAL_PERCENT` | `97` | Critical usage threshold. |
| `DIAG_PSI_WARN_PERCENT` | `20` | PSI some avg60 warning. |
| `DIAG_ADDR` | `127.0.0.1:8080` | HTTP listen address. |
| `DIAG_MCP_PATH` | `/mcp` | Streamable HTTP MCP path. |
| `DIAG_SSE_PATH` | `/sse` | SSE MCP path. |
| `DIAG_TRANSPORT` | `streamable` | `streamable`, `sse` or `both`. |
| `DIAG_STATELESS` | `false` | Streamable HTTP stateless mode. |
| `DIAGNOSTIC_API_KEYS` | empty | Comma/newline separated keys. |
| `DIAGNOSTIC_API_KEYS_FILE` | empty | Path to `keys.txt`, `keys.json` or comma list. |
| `DIAG_ALLOWED_HOSTS` | empty | Optional exact `Host`/`X-Forwarded-Host` allow list. |
| `DIAG_DISABLE_LOCALHOST_PROTECTION` | `false` | Keep false for the default deployment. |
| `DIAG_MAX_OUTPUT_BYTES` | `2097152` | Maximum encoded tool payload before MCP framing. |
| `DIAG_MAX_REQUEST_BODY_BYTES` | `262144` | Max MCP request body size. |
| `DIAG_MAX_STEPS` | `20` | Max Code Mode steps. |
| `DIAG_MAX_ITERATIONS` | `200` | Max Code Mode loop/map iterations. |
| `DIAG_MAX_PROCESS_SCAN` | `5000` | Max numeric `/proc` entries scanned by `list_processes` (hard cap 10000). |
| `DIAG_MAX_CPU_SAMPLE` | `200` | Max processes sampled for CPU usage per request. |
| `DIAG_MAX_RESULT_ITEMS` | `200` | Max returned array/map items. |
| `DIAG_MAX_JSON_DEPTH` | `10` | Code Mode result and function depth. |
| `DIAG_TLS_CERT_FILE` | empty | Server certificate (PEM). Enables HTTPS when set together with `DIAG_TLS_KEY_FILE`. |
| `DIAG_TLS_KEY_FILE` | empty | Server private key (PEM). |
| `DIAG_TLS_CLIENT_CA_FILE` | empty | Client CA bundle (PEM). With a server cert this requires and verifies client certificates (mTLS). |
| `DIAG_TLS_MIN_VERSION` | `1.2` | Minimum TLS version: `1.2` or `1.3`. |

| `DIAG_MAX_CONCURRENT_REQUESTS` | `8` | In-flight requests. |
| `DIAG_MAX_CONCURRENT_STREAMS` | `8` | Long-lived streams. |
| `DIAG_REQUEST_TIMEOUT` | `30s` | POST and DELETE deadline. |
| `DIAG_SESSION_TIMEOUT` | `5m` | Idle MCP session lifetime. |

## Development

```bash
go test -race ./...
go vet ./...
make linux
```

Run the irreversible sandbox test alone on Linux in a disposable process.

```bash
CGO_ENABLED=0 go test -count=1 -tags sandboxcheck -run '^TestSandbox$' ./cmd/agent-diagnostic
```
