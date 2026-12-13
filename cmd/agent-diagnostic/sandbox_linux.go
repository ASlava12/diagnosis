//go:build linux && (amd64 || arm64)

package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Install the same filter on every thread before accepting requests.
func lockDown() error {
	if err := enforceLandlock(); err != nil {
		return err
	}
	if err := installFilter(); err != nil {
		return err
	}
	// Invalid pointers keep startup probes harmless even if the filter fails.
	if _, _, e := syscall.AllThreadsSyscall(unix.SYS_EXECVE, 0, 0, 0); e != unix.EPERM {
		return fmt.Errorf("execve probe: %v", e)
	}
	if _, _, e := syscall.AllThreadsSyscall(unix.SYS_OPENAT, 0, 0, unix.O_WRONLY); e != unix.EPERM {
		return fmt.Errorf("write probe: %v", e)
	}
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil || len(tasks) == 0 {
		return fmt.Errorf("cannot audit threads: %v", err)
	}
	for _, task := range tasks {
		data, e := os.ReadFile("/proc/self/task/" + task.Name() + "/status")
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		// Vintage kernels may not expose either field.
		for _, line := range strings.Split(string(data), "\n") {
			k, v, _ := strings.Cut(line, ":")
			if k == "Seccomp" && strings.TrimSpace(v) != "2" || k == "NoNewPrivs" && strings.TrimSpace(v) != "1" {
				return fmt.Errorf("thread %s failed %s check", task.Name(), k)
			}
		}
	}
	return nil
}

func installFilter() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	arch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		arch = unix.AUDIT_ARCH_AARCH64
	}
	const (
		load  = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equal = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		test  = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
		ret   = unix.BPF_RET | unix.BPF_K
		allow = unix.SECCOMP_RET_ALLOW
		deny  = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
		// Offsets in struct seccomp_data on little endian Linux.
		nr   = 0
		abi  = 4
		arg0 = 16
		arg2 = 32
	)
	filter := []unix.SockFilter{
		{Code: load, K: abi}, {Code: equal, K: arch, Jt: 1}, {Code: ret, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: load, K: nr},
		// Only read-only file descriptors. O_TMPFILE also includes O_DIRECTORY.
		{Code: equal, K: unix.SYS_OPENAT, Jf: 4},
		{Code: load, K: arg2},
		{Code: test, K: unix.O_ACCMODE | unix.O_CREAT | unix.O_TRUNC | unix.O_APPEND | (unix.O_TMPFILE &^ unix.O_DIRECTORY), Jt: 1},
		{Code: ret, K: allow}, {Code: ret, K: deny},
		// Go can create threads, but cannot fork a new process.
		{Code: equal, K: unix.SYS_CLONE, Jf: 4},
		{Code: load, K: arg0}, {Code: test, K: unix.CLONE_THREAD, Jf: 1},
		{Code: ret, K: allow}, {Code: ret, K: deny},
	}
	calls := []uint32{
		unix.SYS_READ, unix.SYS_WRITE, unix.SYS_WRITEV, unix.SYS_CLOSE, unix.SYS_LSEEK, unix.SYS_PREAD64,
		unix.SYS_FSTAT, unix.SYS_STATX, unix.SYS_STATFS, unix.SYS_GETDENTS64, unix.SYS_READLINKAT,
		unix.SYS_FCNTL, unix.SYS_PIPE2, unix.SYS_DUP3,
		unix.SYS_MMAP, unix.SYS_MUNMAP, unix.SYS_MPROTECT, unix.SYS_MADVISE, unix.SYS_BRK,
		unix.SYS_FUTEX, unix.SYS_SCHED_YIELD, unix.SYS_SCHED_GETAFFINITY, unix.SYS_NANOSLEEP, unix.SYS_CLOCK_NANOSLEEP,
		unix.SYS_GETPID, unix.SYS_GETTID, unix.SYS_GETUID, unix.SYS_GETEUID, unix.SYS_GETGID, unix.SYS_GETEGID,
		unix.SYS_RT_SIGACTION, unix.SYS_RT_SIGPROCMASK, unix.SYS_RT_SIGRETURN, unix.SYS_SIGALTSTACK, unix.SYS_TGKILL,
		unix.SYS_CLOCK_GETTIME, unix.SYS_GETTIMEOFDAY, unix.SYS_GETRANDOM, unix.SYS_UNAME,
		unix.SYS_EXIT, unix.SYS_EXIT_GROUP, unix.SYS_RESTART_SYSCALL,
		unix.SYS_SOCKET, unix.SYS_BIND, unix.SYS_LISTEN, unix.SYS_ACCEPT4, unix.SYS_SHUTDOWN,
		unix.SYS_SETSOCKOPT, unix.SYS_GETSOCKOPT, unix.SYS_GETSOCKNAME, unix.SYS_GETPEERNAME,
		unix.SYS_EPOLL_CREATE1, unix.SYS_EPOLL_CTL, unix.SYS_EPOLL_PWAIT, unix.SYS_EVENTFD2,
		unix.SYS_PPOLL,
	}
	// fstatat has different names in the two Linux syscall tables.
	if runtime.GOARCH == "amd64" {
		calls = append(calls, 262, 232)
	} else {
		calls = append(calls, 79)
	}
	for _, call := range calls {
		filter = append(filter, unix.SockFilter{Code: equal, K: call, Jf: 1}, unix.SockFilter{Code: ret, K: allow})
	}
	filter = append(filter, unix.SockFilter{Code: ret, K: deny})
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	switch os.Getenv("DIAG_SANDBOX") {
	case "legacy":
		// Static builds only. The runtime stops the world and synchronizes all
		// existing threads. Future threads inherit both restrictions.
		if _, _, e := syscall.AllThreadsSyscall6(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0, 0); e != 0 {
			return e
		}
		_, _, e := syscall.AllThreadsSyscall6(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&prog)), 0, 0, 0)
		runtime.KeepAlive(filter)
		if e != 0 {
			return e
		}
		return nil
	case "", "tsync":
	default:
		return fmt.Errorf("unknown DIAG_SANDBOX")
	}
	result, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&prog)))
	runtime.KeepAlive(filter)
	if errno != 0 {
		return errno
	}
	if result != 0 {
		return fmt.Errorf("seccomp synchronization failed for thread %d", result)
	}
	return nil
}
