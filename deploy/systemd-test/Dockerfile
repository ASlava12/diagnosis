FROM debian:bookworm-slim AS guest
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends systemd-sysv dbus curl && rm -rf /var/lib/apt/lists/* && rm -f /etc/machine-id /var/lib/dbus/machine-id

FROM debian:bookworm-slim
RUN set -eu; arch=$(dpkg --print-architecture); \
    case "$arch" in amd64) emulator=x86 ;; arm64) emulator=arm ;; *) exit 1 ;; esac; \
    apt-get update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "qemu-system-$emulator" cpio; \
    apt-get download "$(apt-cache depends "linux-image-$arch" | awk '/Depends: linux-image-/{if (!pkg) pkg=$2} END{print pkg}')"; \
    dpkg-deb -x linux-image*.deb /kernel; rm -f linux-image*.deb; rm -rf /var/lib/apt/lists/*
COPY --from=guest / /guest
WORKDIR /src
ENTRYPOINT ["bash", "deploy/systemd-test/boot.sh"]
