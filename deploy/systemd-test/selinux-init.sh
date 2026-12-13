#!/busybox sh
set -eu
# The initramfs root does not support the targeted policy's filesystem
# associations. Move the ephemeral guest to a labelable filesystem.
if [ "$#" = 0 ]; then
    /busybox mkdir /newroot
    /busybox mount -t tmpfs tmpfs /newroot
    for path in /*; do
        if [ "$path" != /newroot ]; then /busybox cp -a "$path" /newroot/; fi
    done
    exec /busybox switch_root /newroot /init relabel
fi
/busybox mount -t proc proc /proc
/busybox mount -t sysfs sys /sys
/busybox mount -t devtmpfs dev /dev
/busybox mount -t selinuxfs selinuxfs /sys/fs/selinux
/busybox dd bs=16M if=/etc/selinux/targeted/policy/policy.33 of=/sys/fs/selinux/load
/busybox mount -t tmpfs tmpfs /run
/busybox mount -t tmpfs -o mode=1777 tmpfs /tmp
/busybox mount -t tmpfs -o mode=1777 tmpfs /var/tmp
/usr/sbin/restorecon -F /
/usr/sbin/restorecon -RF /usr /etc /var /root /bin /sbin /lib /lib64 /guest.sh /tmp /run /dev
test "$(/busybox cat /sys/fs/selinux/enforce)" = 1
exec /sbin/init
