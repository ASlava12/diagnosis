#!/bin/sh
set -eu
release=$1
arch=$2
set -- dist/release/agent-diagnostic_*ubuntu"${release}_${arch}".deb
test "$#" = 1
docker run -e DIAG_TEST_START --platform "linux/$arch" --network none --rm -i "ubuntu:$release" sh -ec '
cat >/tmp/agent.deb
dpkg -i /tmp/agent.deb
test -x /usr/lib/diagnosis/agent-diagnostic
test -x /usr/lib/diagnosis/diagnosis-smart
test "$(stat -c %a /etc/agent-diagnostic/client.key)" = 600
hash=$(tr -d "\n" </etc/agent-diagnostic/client.key | sha256sum | cut -d" " -f1)
test "$(cat /etc/agent-diagnostic/keys.txt)" = "sha256:$hash"
dpkg -i /tmp/agent.deb
test "$(cat /etc/agent-diagnostic/keys.txt)" = "sha256:$hash"
if [ -e /etc/init/agent-diagnostic.conf ]; then
    getent passwd agent-diagnostic >/dev/null
else
    test -f /lib/systemd/system/agent-diagnostic.service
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
dpkg -r agent-diagnostic
test ! -e /usr/lib/diagnosis/agent-diagnostic
' < "$1"
