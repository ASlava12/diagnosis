#!/bin/sh
# Requires the community.docker connection plugin on the controller.
set -eu
inventory=$(mktemp)
name=diagnosis-ansible-$$
container=
cleanup() {
    rm -f -- "$inventory"
    if [ -n "$container" ]; then docker stop -t 1 "$container" >/dev/null; fi
}
trap cleanup EXIT
container=$(docker run --network none -d --rm --name "$name" python:3.13-slim-bookworm sleep 600)
printf '[diagnosis_hosts]\n%s ansible_connection=community.docker.docker ansible_python_interpreter=/usr/local/bin/python ansible_become=false\n' "$name" >"$inventory"
play() {
    ansible-playbook -i "$inventory" deploy/ansible/site.yml "$@"
}
unchanged() {
    output=$(play "$@") || { echo "$output"; exit 1; }
    echo "$output" | grep 'changed=0 .*failed=0'
}
play --check
docker exec "$container" test ! -e /var/lib/diagnosis-installer
play
unchanged
play -e diagnosis_state=absent
unchanged -e diagnosis_state=absent
docker exec "$container" sh -ec 'test ! -e /var/lib/diagnosis-installer && test ! -e /etc/agent-diagnostic && test ! -e /usr/lib/diagnosis'
