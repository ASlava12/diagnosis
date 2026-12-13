#!/bin/bash
# Offline guest with Ubuntu's own kernel and real Upstart as PID 1.
set -euo pipefail
tmp=$(mktemp -d)
container=
cleanup() {
    if [[ -n "$container" ]]; then docker rm "$container" >/dev/null; fi
    find "$tmp" -depth -delete
}
trap cleanup EXIT
kernel=linux-image-3.2.0-150-generic_3.2.0-150.197_amd64.deb
curl -fsSL "https://old-releases.ubuntu.com/ubuntu/pool/main/l/linux/$kernel" -o "$tmp/kernel.deb"
echo "a235c7260e30b1c23cbd7f3de55834fc2e411329c3d80799744f7cd2fc9fea17  $tmp/kernel.deb" | shasum -a 256 -c -
container=$(docker create --platform linux/amd64 ubuntu:12.04)
docker export "$container" >"$tmp/root.tar"
cp dist/release/*ubuntu12.04_amd64.deb "$tmp/agent.deb"
cp dist/release/diagnosis-offline.sh "$tmp/"
touch "$tmp/previous.deb"
if [[ -n "${DIAG_PREVIOUS_DEB:-}" ]]; then cp "$DIAG_PREVIOUS_DEB" "$tmp/previous.deb"; fi
cat >"$tmp/init" <<'GUEST'
#!/bin/bash
mount -t proc proc /proc
mount -t sysfs sys /sys
mount -t devtmpfs dev /dev
mkdir /dev/pts
mount -t devpts devpts /dev/pts
ip link set lo up
uname -a
exec /sbin/init
GUEST
cat >"$tmp/test.conf" <<'UPSTART'
start on startup
console output
script
exec >/dev/console 2>&1
trap 'echo o >/proc/sysrq-trigger' EXIT
set -eu
initctl version
if [ -s /previous.deb ]; then
    dpkg -i /previous.deb
    if [ -d /var/lib/diagnosis-installer ]; then touch /tmp/managed; fi
    sha256sum /etc/agent-diagnostic/keys.txt >/tmp/baseline
fi
cd /
mv /agent.deb "$(sh diagnosis-offline.sh --print-package)"
if [ -s /previous.deb ]; then
    sh diagnosis-offline.sh --upgrade /previous.deb
else
    sh diagnosis-offline.sh --install
fi
if [ -s /previous.deb ]; then sha256sum -c /tmp/baseline; fi
sleep 5
/usr/lib/diagnosis/collect status
grep -q '"manager":"upstart"' /run/diagnosis-status/status.json
grep -q "\"units\"" /run/diagnosis-status/status.json
/usr/lib/diagnosis/collect smart
initctl status agent-diagnostic | grep start/running
bash -c 'exec 3<>/dev/tcp/127.0.0.1/8443; printf "GET /healthz HTTP/1.0\r\n\r\n" >&3; cat <&3' | grep '200 OK'
if [ -f /var/lib/diagnosis-installer/keys.sum ]; then
    admin=/usr/lib/diagnosis/admin
    pid=$(initctl status agent-diagnostic | awk '{print $NF}')
    token=$("$admin" --key-add linux)
    key_id=$("$admin" --key-list | awk '$2=="linux" {print $1}')
    probe() {
        # An unknown endpoint reaches the mux (404) only after authentication.
        printf '%s\n' "$token" | bash -c 'read -r key; exec 3<>/dev/tcp/127.0.0.1/8443; printf "GET /probe HTTP/1.0\r\nHost: 127.0.0.1:8443\r\nAuthorization: Bearer %s\r\n\r\n" "$key" >&3; cat <&3' | grep "^HTTP/1.0 $1 "
    }
    probe 401
    kill -HUP "$pid"
    sleep 1
    probe 404
    "$admin" --key-revoke "$key_id"
    kill -HUP "$pid"
    sleep 1
    probe 401
    kill -0 "$pid"
fi
dpkg -r agent-diagnostic
for p in /etc/diagnosis-utilities.sha256 /etc/init/agent-diagnostic.conf /etc/cron.d/diagnosis /var/lib/diagnosis-installer /run/diagnosis*; do test ! -e "$p"; done
if [ -s /previous.deb ] && [ ! -e /tmp/managed ]; then
    sha256sum -c /tmp/baseline
    getent passwd agent-diagnostic >/dev/null
else
    test ! -e /etc/agent-diagnostic
    if getent passwd agent-diagnostic; then exit 1; fi
fi
if getent passwd diagnosis-status || initctl status agent-diagnostic; then exit 1; fi
echo DIAGNOSIS_VM_OK
end script
UPSTART
tar -C "$tmp" -cf - root.tar kernel.deb agent.deb previous.deb diagnosis-offline.sh init test.conf |
docker run --rm -i debian:bookworm-slim sh -ec '
    mkdir /input /guest
    cd /input
    tar xf -
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends qemu-system-x86 cpio >/dev/null
    dpkg-deb -x kernel.deb /kernel
    cd /guest
    tar xf /input/root.tar
    cp sbin/initctl.distrib sbin/initctl
    mv etc/init etc/init.orig
    mkdir -p etc/init etc/cron.d
    cp /input/test.conf etc/init/
    cp /input/init /input/agent.deb /input/previous.deb /input/diagnosis-offline.sh .
    chmod +x init
    find . | cpio -o -H newc >/guest.cpio
    timeout 150 qemu-system-x86_64 -accel tcg -cpu max -m 768 -nic none -nographic -no-reboot -kernel /kernel/boot/vmlinuz* -initrd /guest.cpio -append "console=ttyS0 rdinit=/init panic=-1 quiet"
' | tee "$tmp/result"
grep -q DIAGNOSIS_VM_OK "$tmp/result"
