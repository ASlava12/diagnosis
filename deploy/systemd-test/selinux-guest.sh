#!/bin/bash
set -eu
export SYSTEMD_PAGER=cat
trap 'echo o >/proc/sysrq-trigger' EXIT
trap 'echo "Failure at $LINENO"; systemctl status agent-diagnostic || true; journalctl -u agent-diagnostic -n 12 || true' ERR
test "$(cat /sys/fs/selinux/enforce)" = 1
tr -d '\000' </proc/1/attr/current | grep -Fx system_u:system_r:init_t:s0
systemctl start agent-diagnostic
curl -fsS --retry 8 --retry-connrefused --retry-delay 1 http://127.0.0.1:8443/readyz | grep '"read_only":true'
pid=$(systemctl show -p MainPID --value agent-diagnostic)
tr -d '\000' <"/proc/$pid/attr/current" | grep -Fx system_u:system_r:diagnosis_agent_t:s0
grep -Eq '^NoNewPrivs:[[:space:]]+1' "/proc/$pid/status"
grep -Eq "^Uid:[[:space:]]+[1-9]" "/proc/$pid/status"
grep -Eq "^Seccomp:[[:space:]]+2" "/proc/$pid/status"
test "$(cat /sys/fs/selinux/enforce)" = 1
test "$(curl -sS -o /dev/null -w "%{http_code}" http://127.0.0.1:8443/mcp)" = 401
echo DIAGNOSIS_SYSTEMD_OK
