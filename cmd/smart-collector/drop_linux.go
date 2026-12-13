package main

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The production collector is static (CGO_ENABLED=0). Apply no_new_privs and
// clear effective, permitted and inheritable capabilities on every Go thread
// before running lm-sensors or publishing. A partial failure is fatal.
func dropCapabilities() error {
	if _, _, errno := syscall.AllThreadsSyscall6(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0, 0); errno != 0 {
		return errno
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var empty [2]unix.CapUserData
	_, _, errno := syscall.AllThreadsSyscall(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&empty)), 0)
	if errno != 0 {
		return errno
	}
	return nil
}
