ARG DISTRO=almalinux:9
FROM ${DISTRO} AS guest
RUN dnf install -y --setopt=install_weak_deps=False systemd dbus cpio && dnf clean all && rm -f /etc/machine-id /var/lib/dbus/machine-id

FROM guest AS kernel
RUN set -eu; mkdir -p /kernel; cd /kernel; \
    dnf install -y --downloadonly --downloaddir=/kernel --setopt=install_weak_deps=False kernel-core; \
    rpmkeys --checksig kernel-core-*.rpm; \
    rpm2cpio kernel-core-*.rpm | cpio -id --quiet '*/vmlinuz' '*/vmlinuz-*'; \
    mkdir -p /out; cp -L lib/modules/*/vmlinuz /out/vmlinuz

FROM diagnosis-init-test:bookworm
COPY --from=guest / /el
COPY --from=kernel /out/ /el-kernel/
