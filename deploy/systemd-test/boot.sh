#!/bin/bash
# Build an ephemeral root filesystem and run a networkless guest.
set -euo pipefail
arch=$(dpkg --print-architecture)
case "$arch" in
    amd64) qemu=(qemu-system-x86_64 -accel tcg); console=ttyS0 ;;
    arm64) qemu=(qemu-system-aarch64 -machine virt); console=ttyAMA0 ;;
    *) exit 2 ;;
esac
if [[ -d /el ]]; then
    root=/el
    rpmarch=$(uname -m)
    # Use the guest's kernel. On aarch64 the distro ships a compressed EFI image.
    kernel=/el-kernel/vmlinuz
    if [[ "$arch" = arm64 ]]; then
        chroot /el /usr/bin/python3 -c '
import sys, zlib
image = sys.stdin.buffer.read()
if image[56:60] != b"ARMd":
    offset = image.index(bytes.fromhex("1f8b08"))
    image = zlib.decompress(image[offset:], 31)
assert image[56:60] == b"ARMd"
sys.stdout.buffer.write(image)' < "$kernel" > /Image
        kernel=/Image
    fi
    cp dist/release/*.el9."$rpmarch".rpm "$root/diagnosis.rpm"
    if [[ -f /previous.rpm ]]; then cp /previous.rpm "$root/previous.rpm"; fi
else
    root=/guest
    kernel=$(echo /kernel/boot/vmlinuz*)
    cp dist/release/*debian12_"$arch".deb "$root/diagnosis.deb"
    if [[ -f /previous.deb ]]; then cp /previous.deb "$root/previous.deb"; fi
fi
cp deploy/systemd-test/guest.sh "$root/guest.sh"
init=/sbin/init
if [[ ${EL_POLICY:-0} = 1 ]]; then
    test -s "$root/etc/selinux/targeted/policy/policy.33"
    chroot "$root" bash -ec 'rpm2cpio /diagnosis.rpm | cpio -id --quiet'
    cp /bin/busybox "$root/busybox"
    cp deploy/systemd-test/selinux-init.sh "$root/init"
    chmod +x "$root/init"
    cp deploy/systemd-test/selinux-guest.sh "$root/guest.sh"
    mkdir -p "$root/etc/agent-diagnostic" "$root/etc/systemd/system/agent-diagnostic.service.d"
    echo 028c4231cc4d4c7796a91aff820170af > "$root/etc/machine-id"
    chmod 600 "$root/etc/machine-id"
    echo offline-test-credential-only > "$root/etc/agent-diagnostic/keys.txt"
    chmod 600 "$root/etc/agent-diagnostic/keys.txt"
    printf '%s\n' '[Service]' 'SELinuxContext=system_u:system_r:diagnosis_agent_t:s0' > "$root/etc/systemd/system/agent-diagnostic.service.d/90-diagnosis.conf"
    init="/init security=selinux selinux=1 enforcing=1"
fi
cd "$root"
mkdir -p dev proc sys run tmp var/tmp
chmod 1777 tmp var/tmp
cat >etc/systemd/system/package-check.service <<'UNIT'
[Unit]
Description=Verify Diagnosis service lifecycle
After=basic.target dbus.service
Wants=basic.target dbus.service

[Service]
Type=oneshot
TimeoutStartSec=240
ExecStart=/bin/bash /guest.sh
StandardOutput=tty
StandardError=tty
TTYPath=/dev/console
UNIT
if [[ ${EL_POLICY:-0} = 1 ]]; then
    # The agent has no system bus dependency. The lifecycle guest exercises D-Bus.
    sed -i "s/ dbus.service//g" etc/systemd/system/package-check.service
fi
find . | cpio -o -H newc > /guest.cpio
timeout 300 "${qemu[@]}" -cpu max -m 1800 -nic none -nographic -no-reboot \
    -kernel "$kernel" -initrd /guest.cpio \
    -append "console=$console quiet rdinit=$init panic=-1 systemd.unit=package-check.service" | tee /tmp/result
grep -q DIAGNOSIS_SYSTEMD_OK /tmp/result
