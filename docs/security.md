# Optional AppArmor and SELinux confinement

Modern DEBs and RPMs include four service profiles in /usr/share/diagnosis/security. Activation is an explicit administrator action. Keep seccomp, device limits and systemd hardening enabled. Select the policy supported by the host. The helper refuses an existing module or conflicting service drop-in.

For AppArmor with apparmor_parser installed, run the following.

```sh
sudo /usr/lib/diagnosis/policy apparmor
sudo systemctl restart agent-diagnostic.service
```

For SELinux, build the module with the target distribution's reference policy headers, make and policy tools. Use a private build directory. The helper needs semodule and restorecon.

```sh
work=$(mktemp -d)
cd "$work"
cp /usr/share/diagnosis/security/diagnosis.{te,fc} .
make -f /usr/share/selinux/devel/Makefile diagnosis.pp
sudo /usr/lib/diagnosis/policy selinux "$PWD/diagnosis.pp"
sudo systemctl restart agent-diagnostic.service
```

On AlmaLinux 9, systemd delivers credentials on a private ramfs labeled `tmpfs_t`. The EL policy allows the agent to read regular files with that label, including other files visible to its UID and mount namespace. It grants no write or execute access to those files. Keep the service’s private devices, temporary directories and inaccessible shared memory settings intact.

The AlmaLinux 9 CI guest builds the module against the distribution’s targeted policy, extracts the RPM and labels its ephemeral filesystem with enforcement enabled. It then boots systemd and starts the packaged agent unit with its SELinux context. The test checks the live domain, process restrictions and readiness. It does not validate collector domains or changes to a host’s installed SELinux modules.

Check /healthz, get_capabilities, systemctl status and the local audit log. Verify the diagnosis_agent profile in enforce mode or diagnosis_agent_t in enforcing SELinux. Port 8443 must have a permitted HTTP port label. Credential and runtime directory labels, DBus rules, vendor utilities and Docker data labels can differ by distribution. Verify collector snapshots after the timers fire. Optional features without access remain unavailable. Neither profile grants a Docker socket. SMART still requires a separately approved device and systemd permissions.

To detach, stop the Diagnosis services and timers first, run `sudo /usr/lib/diagnosis/policy remove`, then start the desired services again. Package removal does this cleanup automatically. The build directory belongs to the administrator. The helper leaves enforcement and unrelated policies unchanged.

## Key access and process isolation

The default profile exposes all supported tools. To exclude dedicated Docker instruments, put `linux:sha256:<64 hex digits>` in keys.txt for that client and restart the agent. Clients still send the original token. Duplicate identities are rejected. The profiles use separate MCP transports and catalogs, including Compact mode and the Code Mode dispatcher. Docker-specific health and collector results are omitted from the Linux view. General system metrics such as host process names may still reflect container workloads. Both profiles expose private system information. Restrict key distribution accordingly.

Each authenticated key has a 10 request/second bucket with a burst of 40 and at most eight simultaneous POST requests. The global request and stream limits remain independent. Saturation returns HTTP 429. Logs omit request paths and query content. Process, interface, service and container labels with common secret markers or path separators are masked. Pattern matching cannot identify every possible secret.

The static daemon installs its filter, probes forbidden operations with invalid arguments and checks available Seccomp and NoNewPrivs fields on each existing thread before listening. Threads created afterwards inherit the filter. Some old kernels do not report all fields. A collector also checks ownership and mode of the fixed program path and resolved target before execution. The files and directories must be root-owned and free of group or other write bits. Setuid and setgid programs are excluded. The collector verifies [SHA-256 pins](hardware.md#utility-integrity) and runs the same open executable. The agent can also enforce [Landlock](install.md#optional-landlock-policy). This assumes trusted administrators and a trusted package supply chain.

## Validating a running configuration

Run `agent-diagnostic --check-config` with the same environment and file access as the service. It checks endpoint syntax, limits, key data and TLS files without starting a listener. Kernel isolation and port availability still require separate checks. `--version` prints the installed binary version.

For a directly readable key file, replace the file atomically and send SIGHUP to the main agent process. Successful reloads invalidate existing MCP sessions, including SSE streams. Clients must reconnect. Failed reloads leave the old credentials active. Environment variables remain fixed until restart. A systemd `LoadCredential` copy is fixed for the lifetime of the service, so changing only the original file requires a restart on units that use that copy.

## Local key administration

Use the packaged admin CLI as root. For standalone installations use the verified `diagnosis-admin.sh` from the matching release. These commands operate only on installer-managed, unchanged hash files. They are unavailable over MCP.

```sh
sudo /usr/lib/diagnosis/admin --key-list
umask 077
sudo /usr/lib/diagnosis/admin --key-add linux > new-client.key
sudo /usr/lib/diagnosis/admin --key-list
```

The output of `--key-add` contains the new token once. Store it privately and avoid shell tracing. Choose `full` instead of `linux` only for clients that need Docker diagnostics. The listing shows a 16-character ID and scope. Use `--key-revoke ID` to remove one identity. The last identity cannot be removed. The original client.key is a copy of the initial token and may become obsolete.

Apply additions before testing the new client. Apply revocations immediately and verify the old client receives HTTP 401. On systemd use `sudo systemctl restart agent-diagnostic.service`. On Upstart use `sudo initctl reload agent-diagnostic`. On SysV use `sudo service agent-diagnostic restart`. File changes alone do not invalidate sessions. Check overrides for additional environment credentials.
