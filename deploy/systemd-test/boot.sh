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
find . | cpio -o -H newc > /guest.cpio
timeout 300 "${qemu[@]}" -cpu max -m 1800 -nic none -nographic -no-reboot \
    -kernel "$kernel" -initrd /guest.cpio \
    -append "console=$console rdinit=/sbin/init panic=-1 quiet systemd.unit=package-check.service" | tee /tmp/result
grep -q DIAGNOSIS_SYSTEMD_OK /tmp/result
