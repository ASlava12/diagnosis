#!/bin/sh
set -eu
image=$1
el=${image##*:}
arch=$2
case "$arch" in amd64) rpmarch=x86_64 ;; arm64) rpmarch=aarch64 ;; *) exit 2 ;; esac
set -- dist/release/agent-diagnostic-*.el"$el"."$rpmarch".rpm
test "$#" = 1
docker run -v "$PWD/dist/release/diagnosis-offline.sh:/offline.sh:ro" --network none --platform "linux/$arch" --rm -i "$image" sh -ec '
cd /tmp
package=$(sh /offline.sh --print-package)
cat >"$package"
ln "$package" /tmp/agent.rpm
sh /offline.sh --preflight
test ! -e /var/lib/diagnosis-installer
sh /offline.sh --install
admin=/usr/lib/diagnosis/admin
cp "$admin" /tmp/admin
"$admin" --verify
"$admin" --dry-run
rpm -V agent-diagnostic
sha256sum /etc/agent-diagnostic/keys.txt /etc/agent-diagnostic/client.key >/tmp/baseline
rpm -U --replacepkgs /tmp/agent.rpm
"$admin" --verify
sha256sum -c /tmp/baseline
unit=/usr/lib/systemd/system/agent-diagnostic.service
test -f "$unit"
if grep -q "^User=agent-diagnostic" "$unit"; then
    test "$(stat -c %G:%a /etc/agent-diagnostic/keys.txt)" = agent-diagnostic:640
else
    grep -q "^LoadCredential=" "$unit"
fi
DIAGNOSTIC_API_KEYS_FILE=/etc/agent-diagnostic/keys.txt /usr/lib/diagnosis/agent-diagnostic &
pid=$!
sleep 1
kill -0 "$pid"
grep -q "^Seccomp:.*2" /proc/$pid/status
kill "$pid"
wait "$pid"
mkdir /run/diagnosis
touch /run/diagnosis/smart.json
rpm -e agent-diagnostic
/tmp/admin --check-removed
test ! -e /usr/share/diagnosis
test ! -e /usr/share/doc/agent-diagnostic
mkdir /etc/agent-diagnostic
echo preserved >/etc/agent-diagnostic/keys.txt
rpm -i /tmp/agent.rpm
rpm -e agent-diagnostic
test "$(cat /etc/agent-diagnostic/keys.txt)" = preserved
rm /etc/agent-diagnostic/keys.txt
ln -s /etc/passwd /etc/agent-diagnostic/keys.txt
if rpm -i /tmp/agent.rpm; then exit 1; fi
test -L /etc/agent-diagnostic/keys.txt
test ! -e /var/lib/diagnosis-installer
test ! -e /usr/lib/diagnosis
' < "$1"
