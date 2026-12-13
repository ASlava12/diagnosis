#!/bin/sh
set -eu
release=$1
arch=$2
case "$release" in
    debian*) image="debian:${release#debian}-slim"; target=$release ;;
    *) image="ubuntu:$release"; target=ubuntu$release ;;
esac
set -- dist/release/agent-diagnostic_*+"${target}_${arch}".deb
test "$#" = 1
tar -C dist/release -cf - diagnosis-offline.sh "${1##*/}" |
docker run -e DIAG_TEST_START --platform "linux/$arch" --network none --rm -i "$image" sh -ec '
cd "$(mktemp -d)"
tar xf - 2>/dev/null
package=$(sh diagnosis-offline.sh --print-package)
test -f "$package"
ln "$package" /tmp/agent.deb
echo extra >>"$package"
if sh diagnosis-offline.sh --install; then exit 1; fi
test ! -e /var/lib/diagnosis-installer
truncate -s -6 "$package"
sh diagnosis-offline.sh --preflight
admin=/tmp/diagnosis-admin
dpkg-deb --fsys-tarfile /tmp/agent.deb | tar -xOf - ./usr/lib/diagnosis/admin > "$admin"
chmod 700 "$admin"
"$admin" --preflight /tmp/agent.deb
test ! -e /var/lib/diagnosis-installer
sh diagnosis-offline.sh --install
"$admin" --verify
test -f /etc/diagnosis-utilities.sha256
"$admin" --pin-utilities
"$admin" --dry-run
test -x /usr/lib/diagnosis/agent-diagnostic
test -x /usr/lib/diagnosis/diagnosis-smart
agent=/usr/lib/diagnosis/agent-diagnostic
test "$("$agent" --version)" = "$(dpkg-query -W -f="\${Version}" agent-diagnostic | cut -d- -f1)"
export DIAGNOSTIC_API_KEYS_FILE=/etc/agent-diagnostic/keys.txt
if [ "$(stat -c %G /etc/agent-diagnostic/keys.txt)" = agent-diagnostic ]; then
    start-stop-daemon --start --chuid agent-diagnostic --exec "$agent" -- --check-config
else
    "$agent" --check-config
fi
test "$(stat -c %a /etc/agent-diagnostic/client.key)" = 600
hash=$(tr -d "\n" </etc/agent-diagnostic/client.key | sha256sum | cut -d" " -f1)
test "$(cat /etc/agent-diagnostic/keys.txt)" = "sha256:$hash"
dpkg -i /tmp/agent.deb
test "$(cat /etc/agent-diagnostic/keys.txt)" = "sha256:$hash"
first=$("$admin" --key-list | cut -d" " -f1)
if "$admin" --key-revoke "$first"; then exit 1; fi
if "$admin" --key-add invalid; then exit 1; fi
if "$admin" --key-revoke ffffffffffffffff; then exit 1; fi
for scope in linux full; do
    token=$("$admin" --key-add "$scope")
    test "${#token}" = 64
    key_id=$(printf %s "$token" | sha256sum | cut -c1-16)
    "$admin" --key-list | grep -Fx "$key_id $scope"
    "$admin" --key-revoke "$key_id"
    test "$("$admin" --key-list)" = "$first full"
done
test "$(cat /etc/agent-diagnostic/keys.txt)" = "sha256:$hash"
if [ -e /etc/init/agent-diagnostic.conf ] || [ -e /etc/init.d/agent-diagnostic ]; then
    getent passwd agent-diagnostic >/dev/null
else
    unit=/lib/systemd/system/agent-diagnostic.service
    test -f "$unit"
    if grep -q "^DynamicUser=yes" "$unit"; then
        test "$(stat -c %a /etc/agent-diagnostic/keys.txt)" = 600
        if ! getent -s systemd group 0 >/dev/null 2>&1; then
            test -s /var/lib/diagnosis-installer/agent-diagnostic.user
        fi
    fi
    if grep -q "^User=agent-diagnostic" "$unit"; then
        test "$(stat -c %G:%a /etc/agent-diagnostic/keys.txt)" = agent-diagnostic:640
        test "$(stat -c %G:%a /etc/agent-diagnostic)" = agent-diagnostic:750
    fi
fi
if [ "${DIAG_TEST_START:-}" = 1 ]; then
    DIAGNOSTIC_API_KEYS_FILE=/etc/agent-diagnostic/keys.txt /usr/lib/diagnosis/agent-diagnostic &
    pid=$!
    sleep 1
    kill -0 "$pid"
    grep -q "^Seccomp:.*2" /proc/$pid/status
    kill "$pid"
    wait "$pid"
fi
for dir in /run/diagnosis /run/diagnosis-status /run/diagnosis-docker; do
    mkdir -p "$dir"
    touch "$dir/.smart-tmp"
done
touch /run/diagnosis/smart.json /run/diagnosis-status/status.json /run/diagnosis-docker/status.json
dpkg -r agent-diagnostic
test ! -e /usr/lib/diagnosis/agent-diagnostic
"$admin" --check-removed
test ! -e /etc/init/agent-diagnostic.conf
test ! -e /etc/init.d/agent-diagnostic
test ! -e /etc/cron.d/diagnosis
test ! -e /etc/agent-diagnostic
test ! -e /var/lib/diagnosis-installer
test ! -e /run/diagnosis
test ! -e /run/diagnosis-status
test ! -e /run/diagnosis-docker
if getent passwd agent-diagnostic; then exit 1; fi
if getent passwd diagnosis-status; then exit 1; fi
if getent group agent-diagnostic; then exit 1; fi
if getent group diagnosis-status; then exit 1; fi
dpkg --purge agent-diagnostic

# Pre-existing credentials, directory metadata, accounts and unrelated
# runtime files must survive upgrade and removal.
useradd -r -M -U -s /usr/sbin/nologin diagnosis-status
before=$(getent passwd diagnosis-status)
mkdir -m 755 /etc/agent-diagnostic
echo private-existing-key >/etc/agent-diagnostic/client.key
chmod 600 /etc/agent-diagnostic/client.key
dpkg -i /tmp/agent.deb
test -s /etc/agent-diagnostic/keys.txt
mkdir /run/diagnosis-status
touch /run/diagnosis-status/keep
touch /run/diagnosis-status/status.json
dpkg -i /tmp/agent.deb
dpkg --purge agent-diagnostic
test "$(stat -c %a /etc/agent-diagnostic)" = 755
test "$(cat /etc/agent-diagnostic/client.key)" = private-existing-key
test ! -e /etc/agent-diagnostic/keys.txt
test -f /run/diagnosis-status/keep
test ! -e /run/diagnosis-status/status.json
test "$(getent passwd diagnosis-status)" = "$before"
rmdir /run/diagnosis-status 2>/dev/null && exit 1
unlink /run/diagnosis-status/keep
rmdir /run/diagnosis-status
echo preserved >/etc/agent-diagnostic/keys.txt
chmod 640 /etc/agent-diagnostic/keys.txt
before=$(stat -c %u:%g:%a /etc/agent-diagnostic/keys.txt)
dpkg -i /tmp/agent.deb
if "$admin" --key-add linux; then exit 1; fi
dpkg -r agent-diagnostic
test "$(stat -c %u:%g:%a /etc/agent-diagnostic/keys.txt)" = "$before"
test "$(cat /etc/agent-diagnostic/keys.txt)" = preserved
dpkg --purge agent-diagnostic
unlink /etc/agent-diagnostic/keys.txt
ln -s /etc/passwd /etc/agent-diagnostic/keys.txt
if dpkg -i /tmp/agent.deb; then exit 1; fi
test -L /etc/agent-diagnostic/keys.txt
test ! -e /var/lib/diagnosis-installer
'
