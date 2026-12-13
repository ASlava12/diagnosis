#!/bin/bash
# Run in a disposable Debian bookworm container. Both guests boot offline.
set -euo pipefail
arch=$(dpkg --print-architecture)
case "$arch" in
 amd64) emulator=x86; qemu=(qemu-system-x86_64 -accel tcg); console=ttyS0 ;;
 arm64) emulator=arm; qemu=(qemu-system-aarch64 -machine virt); console=ttyAMA0 ;;
 *) exit 2 ;;
esac
if [[ ! -d /kernel/boot ]]; then
 apt-get update -qq
 DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "qemu-system-$emulator" busybox-static selinux-policy-default apparmor selinux-policy-dev make cpio
 (cd /tmp; apt-get download "$(apt-cache depends "linux-image-$arch" | awk '/Depends: linux-image-/{if (!pkg) pkg=$2} END{print pkg}')"; dpkg-deb -x linux-image*.deb /kernel)
fi
mkdir -p /policy
cp deploy/security/diagnosis.* /policy/
cp "dist/release/agent-diagnostic-linux-$arch" /policy/agent
cd /policy
apparmor_parser -Q -K diagnosis.apparmor
make -f /usr/share/selinux/devel/Makefile diagnosis.pp
semodule -n -i diagnosis.pp
mkdir -p /guest/{etc,sys,dev,proc,bin,lib,usr/lib/diagnosis,run/credentials/agent-diagnostic.service,tmp}
cd /
for bin in /bin/busybox /usr/bin/{aa-exec,chcon} /usr/sbin/{apparmor_parser,restorecon}; do
 cp -L --parents "$bin" /guest
 for f in $(ldd "$bin" 2>/dev/null | grep -o '/[^ ]*' || true); do cp -L --parents "$f" /guest; done
done
cp -a /etc/{apparmor.d,selinux,passwd,group} /guest/etc/
cp /policy/diagnosis.apparmor /guest/
cp /policy/agent /guest/usr/lib/diagnosis/agent-diagnostic
chmod +x /guest/usr/lib/diagnosis/agent-diagnostic
cat >/guest/init <<'GUEST'
#!/bin/busybox sh
/bin/busybox --install -s /bin
set -eu
trap 'poweroff -f' EXIT
mount -t proc proc /proc
mount -t sysfs sys /sys
mount -t devtmpfs dev /dev
mount -t securityfs securityfs /sys/kernel/security
ip link set lo up
export DIAG_LANDLOCK=required
export DIAG_ADDR=127.0.0.1:8443
export DIAGNOSTIC_API_KEYS_FILE=/run/credentials/agent-diagnostic.service/keys.txt
if grep -q security=apparmor /proc/cmdline; then
 /usr/sbin/apparmor_parser -a -K /diagnosis.apparmor
 echo offline-test-credential-only >"$DIAGNOSTIC_API_KEYS_FILE"
 /usr/bin/aa-exec -p diagnosis_agent -- /usr/lib/diagnosis/agent-diagnostic &
 pid=$!
 label='diagnosis_agent (enforce)'
else
 mkdir -p /sys/fs/selinux
 mount -t selinuxfs selinuxfs /sys/fs/selinux
 dd bs=4M if=/etc/selinux/default/policy/policy.33 of=/sys/fs/selinux/load
 test "$(cat /sys/fs/selinux/enforce)" = 1
 cp /usr/lib/diagnosis/agent-diagnostic /tmp/agent
 mount -t tmpfs tmpfs /usr/lib/diagnosis
 mount -t tmpfs tmpfs /run
 mkdir -p /run/credentials/agent-diagnostic.service
 echo offline-test-credential-only >"$DIAGNOSTIC_API_KEYS_FILE"
 cp /tmp/agent /usr/lib/diagnosis/agent-diagnostic
 /usr/bin/chcon system_u:object_r:var_run_t:s0 /run/credentials
 /usr/sbin/restorecon -RF /usr/lib/diagnosis /run
 cp /bin/busybox /run/sh
 /usr/bin/chcon system_u:object_r:init_exec_t:s0 /run/sh
 /run/sh -c 'exec /usr/lib/diagnosis/agent-diagnostic' &
 pid=$!
 label=system_u:system_r:diagnosis_agent_t:s0
fi
sleep 5
tr -d '\000' <"/proc/$pid/attr/current" | grep -F "$label"
wget -O - http://127.0.0.1:8443/healthz | grep '"read_only":true'
echo DIAGNOSIS_POLICY_OK
GUEST
cd /guest
chmod +x init
find . | cpio -o -H newc >/guest.cpio
for mode in apparmor selinux; do
 timeout 120 "${qemu[@]}" -cpu max -m 1200 -nic none -nographic -no-reboot -kernel /kernel/boot/vmlinuz* -initrd /guest.cpio -append "console=$console rdinit=/init panic=-1 quiet security=$mode lsm=landlock,$mode enforcing=1" |tee "/tmp/$mode.log"
 grep -q DIAGNOSIS_POLICY_OK "/tmp/$mode.log"
done
