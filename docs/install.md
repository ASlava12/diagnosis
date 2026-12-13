# Linux packages and standalone binaries

Get a matching package and SHA256SUMS from the same [release](https://github.com/ASlava12/diagnosis/releases). On an untagged build use the diagnosis-linux artifact from GitHub Actions. Verify downloads on the workstation before installing.

| Ubuntu | Architectures | Service manager |
| --- | --- | --- |
| 12.04 | amd64 | Upstart, **updated kernel required** |
| 22.04 | amd64, arm64 | systemd |
| 26.04 | amd64, arm64 | systemd |

The 12.04 package uses gzip and an Upstart job. The original 3.2 kernel cannot run this agent. [Linux seccomp TSYNC](https://man7.org/linux/man-pages/man2/seccomp.2.html) requires kernel 3.17 or newer with seccomp filtering enabled. Use a maintained kernel. If the required calls are unavailable the daemon exits. Package tests in Ubuntu containers use the host kernel. They verify the package layout, key persistence and removal, not boot on a vintage kernel. The systemd-only timers are not installed on Upstart.

## Install

Example for Ubuntu 22.04 on x86-64, using a directory containing the matching release download.

```bash
sha256sum --check --ignore-missing SHA256SUMS
sudo dpkg -i ./agent-diagnostic_*ubuntu22.04_amd64.deb
sudo systemctl status agent-diagnostic
curl -fsS http://127.0.0.1:8443/healthz
```

On Ubuntu 12.04 use `sha256sum` to compare the file with the matching line in SHA256SUMS and check the job with `sudo status agent-diagnostic`. On modern hosts the package enables the agent, status and hardware timers. Docker metadata collection is opt-in. Set up [disk access](hardware.md) separately with the packaged example in `/usr/share/doc/agent-diagnostic/devices.conf.example`. A package installation uses `/usr/lib/diagnosis`. Avoid mixing manual and package installs. Local units in `/etc/systemd/system` take precedence.

If no key exists, package installation generates a random 256-bit credential in `/etc/agent-diagnostic/client.key` readable only by root. The daemon loads hashes from `/etc/agent-diagnostic/keys.txt`. Transfer the client credential over a trusted channel, store it privately, then remove the plaintext server copy. Never put it in a ticket, log or URL. Existing key files survive upgrades and removal. Revoke obsolete keys explicitly.

## Standalone

`make release` builds four static executables, five packages and SHA256SUMS in `dist/release`. Choose `agent-diagnostic-linux-amd64` or `agent-diagnostic-linux-arm64` for MCP. The optional `diagnosis-smart-linux-ARCH` binary serves all three collector units. Use `chmod 0755` on downloaded binaries. For manual installation see the [README](../README.md). Running the MCP binary alone requires a key, defaults to loopback port 8080 and does not start collectors.

## CI and release

Pull requests and main pushes run tests, the isolated sandbox check, govulncheck for both architectures and binaries, Ubuntu package tests and MCP smoke tests. Build artifacts contain no deployment credentials. Pushing a version tag matching `vX.Y.Z` publishes verified assets to GitHub Releases after successful checks. CI has no SSH credentials and never deploys to hosts.
