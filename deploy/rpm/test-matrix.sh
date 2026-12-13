#!/bin/sh
set -eu
for el in 8 9 10; do
    sh deploy/rpm/test.sh "almalinux:$el" "$1"
    image=rockylinux/rockylinux:$el
    if [ "$el" != 8 ]; then
        printf 'FROM %s\nRUN dnf install -y systemd && dnf clean all\n' "$image" |
            docker build --platform "linux/$1" -t "diagnosis-rocky:$el" -
        image=diagnosis-rocky:$el
    fi
    sh deploy/rpm/test.sh "$image" "$1"
done
