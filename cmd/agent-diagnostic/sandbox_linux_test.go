//go:build linux && (amd64 || arm64) && sandboxcheck

package main

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// Run alone in a disposable test process. Seccomp cannot be removed.
func TestSandbox(t *testing.T) {
	if err := lockDown(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile("/proc/uptime"); err != nil {
		t.Fatal(err)
	}
	// Invalid paths/pointers ensure these probes have no side effects even
	// when the policy is broken. Kernel argument validation would give
	// ENOENT or EFAULT instead of the filter's EPERM.
	for _, flags := range []int{unix.O_WRONLY, unix.O_RDWR, unix.O_CREAT, unix.O_TRUNC, unix.O_APPEND} {
		if _, err := unix.Openat(unix.AT_FDCWD, "", flags, 0); err != unix.EPERM {
			t.Errorf("flags %x: %v", flags, err)
		}
	}
	for _, call := range []uintptr{unix.SYS_EXECVE, unix.SYS_EXECVEAT, unix.SYS_OPENAT2, unix.SYS_UNLINKAT, unix.SYS_MKDIRAT, unix.SYS_RENAMEAT2, unix.SYS_CONNECT} {
		if _, _, err := unix.RawSyscall(call, 0, 0, 0); err != unix.EPERM {
			t.Errorf("syscall %d: %v", call, err)
		}
	}
}

// Run alone with DIAG_LANDLOCK=required. Check Landlock without seccomp
// masking its decision. No bytes are written by either probe.
func TestLandlock(t *testing.T) {
	if os.Getenv("DIAG_LANDLOCK") != "required" {
		t.Skip("requires a Landlock kernel")
	}
	fd, err := unix.Open("/dev/null", unix.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	unix.Close(fd)
	if err := enforceLandlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := unix.Open("/dev/null", unix.O_WRONLY, 0); err != unix.EACCES {
		t.Fatalf("write open: %v", err)
	}
	if _, err := os.ReadFile("/proc/uptime"); err != nil {
		t.Fatal(err)
	}
}
