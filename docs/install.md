# Linux packages and standalone binaries

Get a matching package and SHA256SUMS from the same [release](https://github.com/ASlava12/diagnosis/releases). On an untagged build use the diagnosis-linux artifact from GitHub Actions. Verify downloads on the workstation before installing.

| Distribution | Architectures | Service manager |
| --- | --- | --- |
| Ubuntu 12.04 | amd64 | Upstart or SysVinit with optional cron |
| Ubuntu 14.04 | amd64, arm64 | Upstart or SysVinit with optional cron |
| Ubuntu 16.04, 18.04, 20.04 and Debian 11 | amd64, arm64 | systemd with a static service account |
| Ubuntu 22.04, 24.04, 26.04 and Debian 12, 13 | amd64, arm64 | systemd with DynamicUser and LoadCredential |

The matrix contains 21 DEBs. Container tests exercise installation and removal on distribution userspace with a shared kernel. Only the Precise test boots the original Ubuntu kernel. For Proxmox VE 7, 8 and 9 select the underlying Debian 11, 12 or 13 package respectively. Native Proxmox hosts have not been tested.

On Ubuntu 16.04 tmpfiles creates the snapshot directories. Older systemd versions provide fewer unit restrictions. The agent still requires the built-in seccomp filter.

The 12.04 and 14.04 packages set `DIAG_SANDBOX=legacy` explicitly. Static Go builds apply the same BPF filter through prctl on every thread. Contemporary installations default to TSYNC. Both paths fail closed and probe the execution and write restrictions before listening. The legacy kernel needs seccomp filter and no_new_privs support. Test coverage includes Ubuntu 3.2.0-150-generic with Upstart 1.5 in offline QEMU. Run `bash deploy/deb/test-precise-vm.sh` after building the release to reproduce it. This does not establish support for every 3.2 build.

On a legacy host the package uses Upstart when available, otherwise a SysV script. If /etc/cron.d exists, cron runs status every two minutes and hardware sampling every fifteen minutes. Collectors run as diagnosis-status. The cron wrapper uses a fixed initctl listing for Upstart. Legacy collection grants no raw disk access. Ensure any pre-existing credential directory and keys.txt permit the agent-diagnostic account to traverse and read them. The installer preserves existing permissions.

## Install

For automatic DEB or RPM selection, verify `diagnosis-offline.sh` against the signed manifest first. Run these commands from a trusted private directory. The script reads distribution metadata and native package architecture locally. It checks the selected package against an embedded SHA-256 digest before extracting anything. It does not download files or configure repositories.

```sh
sh ./diagnosis-offline.sh --print-package
# Copy the requested package into this directory.
sudo sh ./diagnosis-offline.sh --preflight
sudo sh ./diagnosis-offline.sh --install
```

Use `--no-start` for a staged installation. Use `--upgrade ./PREVIOUS.deb` or `--upgrade ./PREVIOUS.rpm` with an independently verified previous package for rollback. Unsupported systems stop before installation.

Example for Ubuntu 22.04 on x86-64, using a directory containing the matching release download.

```bash
sha256sum --check --ignore-missing SHA256SUMS
sudo dpkg -i ./agent-diagnostic_*ubuntu22.04_amd64.deb
sudo systemctl status agent-diagnostic
curl -fsS http://127.0.0.1:8443/healthz
```

On minimal systemd hosts without group lookup through nss-systemd, the 0.10.0 collectors can fail with `216/GROUP`. Starting with 1.0.0, installation and upgrade create a local system account in this case so that the collectors can resolve the snapshot group. Modern units still use `LoadCredential` and the key file stays root-only. Removal cleans up the account if it is unchanged.

On Ubuntu 12.04 use `sha256sum` to compare the file with the matching line in SHA256SUMS and check the job with `sudo status agent-diagnostic`. On modern hosts the package enables the agent, status and hardware timers. Docker metadata collection is opt-in. Set up [disk access](hardware.md) separately with the packaged example in `/usr/share/doc/agent-diagnostic/devices.conf.example`. A package installation uses `/usr/lib/diagnosis`. Avoid mixing manual and package installs. Local units in `/etc/systemd/system` take precedence.

If no key exists, package installation generates a random 256-bit credential in `/etc/agent-diagnostic/client.key` readable only by root. The daemon loads hashes from `/etc/agent-diagnostic/keys.txt`. Transfer the client credential over a trusted channel, store it privately, then remove the plaintext server copy. Never put it in a ticket, log or URL. Pre-existing key files survive upgrades and removal. Revoke obsolete keys explicitly.

## Standalone

`make release` builds four static executables, 21 DEBs, diagnosis-offline.sh, install-diagnosis.sh, install-diagnosis-alpine.sh, diagnosis-admin.sh, a CycloneDX SBOM and SHA256SUMS in `dist/release`. Choose `agent-diagnostic-linux-amd64` or `agent-diagnostic-linux-arm64` for MCP. The optional `diagnosis-smart-linux-ARCH` binary serves all three collector units. Use `chmod 0755` on downloaded binaries. For manual installation see the [README](../README.md). Running the MCP binary alone requires a key, defaults to loopback port 8080 and does not start collectors.

For a managed systemd installation, verify the installer and both matching binaries from a single release in a trusted directory. Run `sudo sh ./install-diagnosis.sh` there. It installs under /usr/local and refuses to replace an existing installation. A bare executable creates no service, key or persistent state on its own.

## Removal

- DEB users can run `sudo dpkg -r agent-diagnostic`. Use `sudo dpkg --purge agent-diagnostic` to remove residual dpkg configuration metadata too.
- Standalone installer users can run `sudo /usr/local/sbin/uninstall-diagnosis`.

Removal stops services and timers, unlinks owned startup entries, removes generated keys, collector snapshots and installed policies, then deletes unchanged service accounts and groups created by the installer. Keep /var/lib/diagnosis-installer intact until removal. Its private records contain checksums and account identities. They contain no raw client token.

Pre-existing files and accounts, edited generated configuration, user-created drop-ins, local client copies and system audit or package logs are retained. Empty installation-owned config directories are removed. A manual copy or upgrade from 0.5 has no original ownership record. Earlier credentials, accounts and runtime data with ambiguous ownership are preserved. Review them separately. An exact filesystem rollback including operating system logs and account database backups requires a pre-install system snapshot.

## CI and release

Pull requests and main pushes run tests, the isolated sandbox check, govulncheck for both architectures and binaries, Ubuntu package tests and MCP smoke tests. Build artifacts contain no deployment credentials. Pushing a version tag matching `vX.Y.Z` publishes verified assets to GitHub Releases after successful checks. CI has no SSH credentials and never deploys to hosts.

## Release verification and managed upgrades

Download SHA256SUMS, SHA256SUMS.sigstore.json and the required files from the same release into a trusted directory. With Cosign 3 on the workstation, verify the signing identity and then the downloaded files. The signed manifest covers the DEBs, executables, scripts and diagnosis.cdx.json (CycloneDX inventory of the shipped Go binaries).

```sh
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
  --certificate-identity https://github.com/ASlava12/diagnosis/.github/workflows/release.yml@refs/tags/v1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

The administrative script runs locally as root. No lifecycle operation is reachable from MCP. Examples for a verified package on Jammy amd64 follow.

```sh
deb=./agent-diagnostic_1.0.0-1+ubuntu22.04_amd64.deb
sudo sh diagnosis-admin.sh --preflight "$deb"
sudo env DIAG_NO_START=1 dpkg -i "$deb"
sudo sh diagnosis-admin.sh --verify
sudo sh diagnosis-admin.sh --dry-run
```

Omit DIAG_NO_START for a regular installation. On a fresh install this flag also skips timer and cron activation. On a legacy host the job can be started manually. Preflight checks package compatibility and path conflicts. It cannot prove the kernel will accept the filter. Verification compares installed runtime files with local SHA-256 records. It excludes optional documentation and administrator credentials. Keep a verified copy of diagnosis-admin.sh outside the installation to run `sudo sh diagnosis-admin.sh --check-removed` after removal. The audit reports potential leftovers, including preserved local files, and never deletes them.

For a DEB upgrade with rollback use `sudo sh diagnosis-admin.sh --upgrade-deb NEW.deb PREVIOUS.deb` with verified packages for the same distribution release and architecture. The previous package must match the installed version. The wrapper reinstalls it if configuration, integrity checking or an active service check fails. Direct apt and dpkg upgrades do not invoke this wrapper.

For systemd standalone installations use `sudo sh install-diagnosis.sh --preflight`, then install normally or pass `--no-start`. Later, run the new installer with `--upgrade` beside both new verified binaries. This updates the binaries, guards older uninstallers against unknown arguments, preserves units and keys, and restores the previous binaries if the restart check fails. Never pass options to a 0.6 uninstaller before this upgrade. It removes the service even when given --dry-run. The uninstaller supports `--dry-run` before removal. After upgrading an active service, the standalone and offline installers check process state for four seconds and require HTTP 200 with the expected read-only JSON from `/readyz` within five seconds. A failed check triggers rollback. Run an authenticated query afterwards. Rollback cannot recover from power loss, disk failure or an unavailable previous package.

The probe uses `127.0.0.1:8443` over HTTP. Set `DIAG_PROBE_PORT` when changing the port. For HTTPS, set `DIAG_PROBE_CA` to a trusted CA file and use a certificate valid for 127.0.0.1. For mutual TLS also supply `DIAG_PROBE_CERT` and `DIAG_PROBE_KEY`. HTTPS needs curl. Test the same settings before upgrading with the new release’s `sudo sh diagnosis-admin.sh --ready`. Pass the variables through sudo explicitly. If the endpoint is unreachable from IPv4 loopback, use a staged upgrade with the service stopped and verify it after manual startup. Direct package manager commands do not run the offline installer’s rollback checks.

## APT archive

The signed archive is published on the apt branch. Check the key fingerprint before installing it and scope trust to this repository. Use the suite matching the distribution. Ubuntu suites in release order are precise, trusty, xenial, bionic, focal, jammy, noble and resolute. Debian suites are bullseye, bookworm and trixie. Check that the release is published for the suite before enabling it.

```sh
base=https://raw.githubusercontent.com/ASlava12/diagnosis/apt
curl -fsSL "$base/diagnosis.gpg" -o diagnosis.gpg
test "$(gpg --show-keys --with-colons diagnosis.gpg | awk -F: '/^fpr:/{print $10;exit}')" = C31099E27F9A8B04C3356DCB44D7392A92EB31C0 || exit 1
sudo install -m 0644 diagnosis.gpg /usr/share/keyrings/diagnosis.gpg
echo "deb [signed-by=/usr/share/keyrings/diagnosis.gpg] $base jammy main" | sudo tee /etc/apt/sources.list.d/diagnosis.list
sudo apt-get update
sudo apt-get install agent-diagnostic
```

The repository source and public key are administrator-managed. To detach the archive, remove the two files you created above. For Precise amd64 prefer the verified offline DEB due to legacy HTTPS and APT support. The archive also contains a precise index. Release maintainers build indexes with `python3 deploy/deb/apt.py VERIFIED_RELEASE_DIR APT_CHECKOUT --key FINGERPRINT` using an offline signing key, then publish the signed files to the apt branch. The signing key stays outside GitHub Actions.

## Optional Landlock policy

On systems that support [Landlock](https://docs.kernel.org/userspace-api/landlock.html), set `DIAG_LANDLOCK=required` in the agent environment to deny execution, write opens, file creation and removal on all agent threads. The agent also handles cross-directory references on ABI 2 and later and truncation on ABI 3 and later. This mode fails startup if enforcement fails. Existing open descriptors, including the logging stream, remain usable. The policy leaves read access to existing filesystem permissions, the diagnostic allowlist and any host security profile.

The default is `off` for older kernels. Seccomp remains mandatory in either case. Check `get_capabilities.landlock` after restart. The collector runs separately from this policy.

## Ansible deployment

The [playbook](../deploy/ansible/site.yml) targets the inventory group `diagnosis_hosts`. Use a controller with ansible-core 2.21 and Debian or Ubuntu hosts with a compatible Python interpreter. Use the offline installer directly on legacy hosts where Python is too old.

Place the verified `diagnosis-offline.sh` and matching DEBs in a private controller directory. Set `diagnosis_previous_dir` to a directory of verified rollback packages before upgrading. The role rejects downgrades and partially installed packages. Check mode reports planned changes without running the installer. Existing services keep their local configuration. The role does not fetch client tokens.

```sh
ansible-playbook -i inventory deploy/ansible/site.yml --check -e diagnosis_release_dir=/srv/diagnosis/current
ansible-playbook -i inventory deploy/ansible/site.yml -e diagnosis_release_dir=/srv/diagnosis/current -e diagnosis_previous_dir=/srv/diagnosis/previous
ansible-playbook -i inventory deploy/ansible/site.yml -e diagnosis_state=absent
```

The last command removes the package from the selected hosts. Use `--limit` to restrict the inventory. Run `sh deploy/ansible/test.sh` from the repository root after building the release to check installation and removal in an offline Debian 12 container. This test uses the community.docker connection plugin.

## Rocky Linux and AlmaLinux

Run `make release rpm` with Docker to build the complete release. The RPM target adds six packages to the manifest and updates the offline selector. Use the same major release and architecture as the target host. Rocky Linux and AlmaLinux share each EL build.

| Major | RPM suffix | Service |
| --- | --- | --- |
| 8 | el8.x86_64 or el8.aarch64 | systemd with a static account |
| 9 | el9.x86_64 or el9.aarch64 | systemd with DynamicUser |
| 10 | el10.x86_64 or el10.aarch64 | systemd with DynamicUser |

Use the verified offline installer above from the release directory. RPM preflight runs a test transaction. The actual transaction checks paths in the pre-install script. Dependencies including systemd must already be present. The release manifest covers the original RPM files. Use independently verified originals for offline rollback. Run `sudo /usr/lib/diagnosis/admin --verify` and check the service after installation. Review the [optional SELinux policy](security.md) before enabling it. For removal use `sudo rpm -e agent-diagnostic`.

Run `sh deploy/rpm/test-matrix.sh arm64` or substitute `amd64` on an x86-64 build host. The tests use distribution containers with the host kernel. They cover installation, reinstallation, agent startup, key preservation, symlink rejection and removal. The CI job also boots Debian 12 and AlmaLinux 9 with their distribution kernels in offline QEMU guests. It upgrades from 0.10.0, verifies credentials and process restrictions, starts both timed collectors, rotates a key and checks removal. A separate AlmaLinux 9 guest tests the [agent under enforcing SELinux](security.md). Debian kernel guests also exercise SELinux and AppArmor.

### Signed DNF repository

After the first RPM release is published, download the repository key on a trusted workstation. Compare its fingerprint with the value below before copying it to the host. DNF imports RPM package keys into the system key database. Only import a key you trust for that purpose.

```sh
curl -fsSLo diagnosis.asc https://raw.githubusercontent.com/ASlava12/diagnosis/rpm/diagnosis.asc
test "$(gpg --show-keys --with-colons diagnosis.asc | awk -F: '/^fpr:/{print $10;exit}')" = C31099E27F9A8B04C3356DCB44D7392A92EB31C0 || exit 1
sudo install -m 0644 diagnosis.asc /etc/pki/rpm-gpg/diagnosis.asc
```

Create `/etc/yum.repos.d/diagnosis.repo` with these literal values. Leave both signature checks enabled.

```ini
[diagnosis]
name=Diagnosis
baseurl=https://raw.githubusercontent.com/ASlava12/diagnosis/rpm/$releasever/$basearch
gpgkey=file:///etc/pki/rpm-gpg/diagnosis.asc
gpgcheck=1
repo_gpgcheck=1
enabled=1
```

Install with `sudo dnf install agent-diagnostic`. The repository file, key and DNF cache are administrator-managed and independent of the agent package. Repository copies carry an additional RPM signature and differ from the original release files used by the offline installer.

To publish from an authenticated release, run `python3 deploy/rpm/repo.py VERIFIED_RELEASE_DIR RPM_CHECKOUT --key FINGERPRINT` after building the packaging image. Use the existing RPM branch as the destination for updates. The script checks package hashes, signs headers with local GPG, verifies each embedded signature and signs repository metadata. Only public material enters the packaging container. Test the staged repository with `sh deploy/rpm/test-repo.sh "$PWD/RPM_CHECKOUT"` before publishing. CI uses a disposable key.

## Alpine Linux with OpenRC

Use the verified `install-diagnosis-alpine.sh` and both Linux binaries for your architecture in a private directory. The installer requires OpenRC, GNU coreutils, shadow and flock. The Alpine 3.24 test image installs `openrc coreutils shadow` on top of BusyBox. Manage those prerequisites separately. The installer leaves existing cron settings and system dependencies in place.

```sh
sudo sh ./install-diagnosis-alpine.sh --preflight
sudo sh ./install-diagnosis-alpine.sh
sudo rc-service agent-diagnostic status
sudo rc-service crond status
```

The service starts on loopback port 8443 under agent-diagnostic. OpenRC starts the unprivileged collector once at service startup. BusyBox crond must be running to refresh snapshots every two minutes. The dedicated diagnosis-status account and its crontab must be available for the installer to create. The collector reads OpenRC state markers without executing service scripts. The first snapshot may show the service as activating. Started markers do not guarantee process liveness. If the collector lacks access to those markers, OpenRC service metrics stay unavailable.

Use `--no-start` to skip automatic startup and default runlevel registration. Use `--upgrade` with a verified new installer and binaries to replace both executables and keep the installed OpenRC scripts and credentials. Use `sudo /usr/local/sbin/uninstall-diagnosis --dry-run` to preview cleanup and omit the flag to uninstall. Modified files and accounts are preserved. OS account database backups, package manager history and system logs are managed by the host.

Run `sh deploy/openrc/test.sh arm64` or substitute `amd64` to exercise the service in a disposable Alpine container. The test starts OpenRC services inside Docker and does not boot a full Alpine VM.
