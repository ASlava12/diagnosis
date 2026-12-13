#!/bin/bash
set -euo pipefail
cleanup() {
    code=$?
    if ((code)); then
        systemctl --no-pager status agent-diagnostic diagnosis-status diagnosis-smart || true
        journalctl --no-pager -u agent-diagnostic -u diagnosis-status -u diagnosis-smart -n 40 || true
    fi
    echo o >/proc/sysrq-trigger
}
trap cleanup EXIT
trap 'echo "Failure at guest.sh line $LINENO"' ERR
systemctl --version | head -1
test "$(cat /proc/1/comm)" = systemd
uname -r
if [[ -f /diagnosis.rpm ]]; then
    install=(rpm -U)
    remove=(rpm -e)
    ext=rpm
else
    install=(dpkg -i)
    remove=(dpkg -r)
    ext=deb
fi
if [[ -f /previous.$ext ]]; then
    "${install[@]}" "/previous.$ext"
    sha256sum /etc/agent-diagnostic/{keys.txt,client.key} >/tmp/baseline
fi
"${install[@]}" "/diagnosis.$ext"
if [[ -f /tmp/baseline ]]; then sha256sum -c /tmp/baseline; fi
cp /usr/lib/diagnosis/admin /tmp/admin
/tmp/admin --verify
health() {
    curl -fsS --retry 10 --retry-connrefused --retry-delay 1 http://127.0.0.1:8443/healthz | grep '"read_only":true'
    systemctl is-active --quiet agent-diagnostic
    pid=$(systemctl show -p MainPID --value agent-diagnostic)
    grep -Eq '^Uid:[[:space:]]+[1-9]' "/proc/$pid/status"
    grep -Eq '^Seccomp:[[:space:]]+2' "/proc/$pid/status"
    grep -Eq '^NoNewPrivs:[[:space:]]+1' "/proc/$pid/status"
    grep -Eq '^CapEff:[[:space:]]+0+$' "/proc/$pid/status"
}
health
/tmp/admin --ready
for timer in diagnosis-status diagnosis-smart; do
    systemctl is-active --quiet "$timer.timer"
    systemctl start "$timer.service"
done
test -s /run/diagnosis/smart.json
grep -q '"manager":"systemd"' /run/diagnosis-status/status.json
grep -q '"name":"agent-diagnostic.service"' /run/diagnosis-status/status.json
test "$(stat -c %a /etc/agent-diagnostic/client.key)" = 600
token=$(/tmp/admin --key-add linux)
key_id=$(/tmp/admin --key-list | awk '$2=="linux" {print $1}')
probe() {
    local status
    status=$(printf 'header = "Authorization: Bearer %s"\n' "$token" |
        curl -sS -K - -o /dev/null -w '%{http_code}' http://127.0.0.1:8443/probe)
    test "$status" = "$1"
}
probe 401
systemctl restart agent-diagnostic
health
/tmp/admin --ready
probe 404
/tmp/admin --key-revoke "$key_id"
systemctl restart agent-diagnostic
health
/tmp/admin --ready
probe 401
"${remove[@]}" agent-diagnostic
/tmp/admin --check-removed
test ! -e "/proc/$pid"
if systemctl is-active --quiet agent-diagnostic; then exit 1; fi
echo DIAGNOSIS_SYSTEMD_OK
