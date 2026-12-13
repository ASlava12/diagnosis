#!/bin/sh
set -eu
arch=$1
tar -C dist/release -cf - diagnosis-admin.sh install-diagnosis.sh "agent-diagnostic-linux-$arch" "diagnosis-smart-linux-$arch" "agent-diagnostic_${VERSION:-1.0.0}-1+ubuntu22.04_${arch}.deb" |
docker run --rm --platform "linux/$arch" --network none -i ubuntu:22.04 bash -ec '
tar xf - 2>/dev/null
sh install-diagnosis.sh --no-start
mkdir -p /run/systemd/system /tmp/stub
cat > /tmp/stub/systemctl <<EOF_STUB
#!/bin/sh
if [ "\$1" = show ]; then echo 0; fi
if [ "\$1" = restart ]; then
    echo restart >> /tmp/restarts
    test -f /tmp/fail || { touch /tmp/fail; exit 1; }
fi
EOF_STUB
chmod 755 /tmp/stub/systemctl
if PATH=/tmp/stub:$PATH sh install-diagnosis.sh --upgrade; then exit 1; fi
test "$(wc -l </tmp/restarts)" = 2
# The service manager reports active with no restarts, but the API is down.
if PATH=/tmp/stub:$PATH sh install-diagnosis.sh --upgrade >/tmp/log 2>&1; then exit 1; fi
grep "Agent readiness check failed" /tmp/log
grep "Restored previous binaries" /tmp/log
test "$(wc -l </tmp/restarts)" = 4
sh diagnosis-admin.sh --verify
rmdir /run/systemd/system
/usr/local/sbin/uninstall-diagnosis
dpkg -i ./*.deb
dpkg-deb -R ./*.deb /tmp/pkg
echo "exit 1" >>/tmp/pkg/DEBIAN/postinst
dpkg-deb -b /tmp/pkg /tmp/bad.deb
if sh diagnosis-admin.sh --upgrade-deb /tmp/bad.deb ./*.deb; then exit 1; fi
dpkg-query -W -f="\${Status}" agent-diagnostic |grep "install ok installed"
sh diagnosis-admin.sh --verify
dpkg -r agent-diagnostic
sh diagnosis-admin.sh --check-removed
'
