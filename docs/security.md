# Optional AppArmor and SELinux confinement

Modern DEBs include four service profiles in /usr/share/diagnosis/security. Activation is an explicit administrator action. Keep seccomp, device limits and systemd hardening enabled. Select the policy supported by the host. The helper refuses an existing module or conflicting service drop-in.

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

Check /healthz, get_capabilities, systemctl status and the local audit log. Verify the diagnosis_agent profile in enforce mode or diagnosis_agent_t in enforcing SELinux. Port 8443 must have a permitted HTTP port label. Credential and runtime directory labels, DBus rules, vendor utilities and Docker data labels can differ by distribution. Verify collector snapshots after the timers fire. Optional features without access remain unavailable. Neither profile grants a Docker socket. SMART still requires a separately approved device and systemd permissions.

To detach, stop the Diagnosis services and timers first, run `sudo /usr/lib/diagnosis/policy remove`, then start the desired services again. Package removal does this cleanup automatically. The build directory belongs to the administrator. The helper leaves enforcement and unrelated policies unchanged.
