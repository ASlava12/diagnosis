#!/bin/sh
set -eu
arch=$1
tar -C dist/release -cf - install-diagnosis.sh diagnosis-admin.sh "agent-diagnostic-linux-$arch" "diagnosis-smart-linux-$arch" |
docker run --rm --platform "linux/$arch" --network none -i ubuntu:22.04 sh -ec '
tar xf -
sh install-diagnosis.sh --preflight
test ! -e /var/lib/diagnosis-installer
sh install-diagnosis.sh --no-start
sh diagnosis-admin.sh --verify
test -f /etc/diagnosis-utilities.sha256
sh diagnosis-admin.sh --pin-utilities
token=$(sh diagnosis-admin.sh --key-add linux)
key_id=$(printf %s "$token" | sha256sum | cut -c1-16)
sh diagnosis-admin.sh --key-list | grep -Fx "$key_id linux"
sh diagnosis-admin.sh --key-revoke "$key_id"
/usr/local/sbin/uninstall-diagnosis --dry-run
sh install-diagnosis.sh --upgrade
test -x /usr/local/bin/agent-diagnostic
test -f /etc/systemd/system/diagnosis-status.timer
if sh install-diagnosis.sh; then exit 1; fi
mkdir -p /etc/systemd/system/timers.target.wants
ln -s /etc/systemd/system/diagnosis-status.timer /etc/systemd/system/timers.target.wants/
echo custom > /etc/agent-diagnostic/env
/usr/local/sbin/uninstall-diagnosis
test ! -L /etc/systemd/system/timers.target.wants/diagnosis-status.timer
test ! -e /etc/systemd/system/diagnosis-status.timer
test ! -e /usr/local/bin/agent-diagnostic
test ! -e /usr/local/bin/diagnosis-smart
test ! -e /usr/local/sbin/uninstall-diagnosis
test ! -e /var/lib/diagnosis-installer
test ! -e /etc/diagnosis-utilities.sha256
test ! -e /etc/agent-diagnostic/keys.txt
test ! -e /etc/agent-diagnostic/client.key
test "$(cat /etc/agent-diagnostic/env)" = custom
if getent passwd diagnosis-status; then exit 1; fi
'

# Emulate the old no-argument cleanup entry point and verify that the
# upgrade protects it before accepting a preview or an unknown option.
tar -C dist/release -cf - install-diagnosis.sh diagnosis-admin.sh "agent-diagnostic-linux-$arch" "diagnosis-smart-linux-$arch" |
docker run --rm --platform "linux/$arch" --network none -i ubuntu:22.04 sh -ec '
tar xf - 2>/dev/null
sh install-diagnosis.sh
state=/var/lib/diagnosis-installer
entry=/usr/local/sbin/uninstall-diagnosis
sed -n "/^uninstall() {/,$ p" "$entry" >/tmp/body
{ echo "#!/bin/sh"; echo "set -eu"; cat /tmp/body; } >"$state/uninstall"
cp "$state/uninstall" "$entry"
sha256sum "$entry" >"$state/uninstall-diagnosis.sum"
sh install-diagnosis.sh --upgrade
"$entry" --dry-run
if "$entry" --invalid; then exit 1; fi
sh diagnosis-admin.sh --verify
"$entry"
sh diagnosis-admin.sh --check-removed
'
