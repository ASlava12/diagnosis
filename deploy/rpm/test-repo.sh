#!/bin/sh
set -eu
for el in 8 9 10; do
    docker run --rm --network none -v "$1:/repo:ro" "almalinux:$el" sh -ec '
        mkdir /tmp/repos
        cat >/tmp/repos/diagnosis.repo <<REPO
[diagnosis]
name=Diagnosis
baseurl=file:///repo/\$releasever/\$basearch
gpgkey=file:///repo/diagnosis.asc
gpgcheck=1
repo_gpgcheck=1
enabled=1
REPO
        dnf --setopt=reposdir=/tmp/repos --setopt=install_weak_deps=False -y install agent-diagnostic
        /usr/lib/diagnosis/admin --verify
        rpm -e agent-diagnostic
        test ! -e /var/lib/diagnosis-installer
    '
done
