FROM almalinux:9 AS tools
RUN dnf install -y --setopt=install_weak_deps=False selinux-policy-targeted selinux-policy-devel policycoreutils make && dnf clean all
FROM tools AS policy
WORKDIR /policy
COPY diagnosis.* ./
RUN make -f /usr/share/selinux/devel/Makefile diagnosis.pp && semodule -n -i diagnosis.pp

FROM diagnosis-init-test:el9
RUN apt-get update -qq && apt-get install -y --no-install-recommends busybox-static
COPY --from=policy /etc/selinux /el/etc/selinux
COPY --from=policy /usr/sbin/restorecon /el/usr/sbin/restorecon
ENV EL_POLICY=1
