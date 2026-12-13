#!/bin/sh
set -eu
arch=$1
docker build --platform "linux/$arch" -t diagnosis-alpine:3.24 deploy/openrc
docker run --network none --platform "linux/$arch" --rm -v "$PWD/dist/release:/release:ro" -w /release diagnosis-alpine:3.24 sh -ec '
mkdir -p /run/openrc
touch /run/openrc/softlevel
installer=./install-diagnosis-alpine.sh
sh "$installer" --preflight
test ! -e /var/lib/diagnosis-installer
sh "$installer" --no-start
test ! -e /etc/runlevels/default/agent-diagnostic
sh diagnosis-admin.sh --verify
/usr/local/sbin/uninstall-diagnosis
sh diagnosis-admin.sh --check-removed
sh "$installer"
sleep 2
rc-service agent-diagnostic status
pid=$(cat /run/agent-diagnostic.pid)
test "$(stat -c %U /proc/$pid)" = agent-diagnostic
grep -q "^Seccomp:.*2" /proc/$pid/status
wget -qO- http://127.0.0.1:8443/healthz | grep read_only
su -s /bin/sh -c /usr/local/bin/diagnosis-collect diagnosis-status
grep -q openrc /run/diagnosis-status/status.json
grep -q "\"name\":\"agent-diagnostic\",\"state\":\"active\"" /run/diagnosis-status/status.json
test -s /run/diagnosis/smart.json
sha256sum /etc/agent-diagnostic/keys.txt >/tmp/keys
sh "$installer" --upgrade
sha256sum -c /tmp/keys
rc-service agent-diagnostic status
sh diagnosis-admin.sh --verify
/usr/local/sbin/uninstall-diagnosis --dry-run
/usr/local/sbin/uninstall-diagnosis
sh diagnosis-admin.sh --check-removed
test ! -e /usr/local/sbin
'
