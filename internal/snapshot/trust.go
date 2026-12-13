package snapshot

import (
	"os"
	"path/filepath"
	"syscall"
)

// Fixed system paths only. Check both the lookup directories and the
// resolved target, rejecting user-writable or privileged executables.
func TrustedExecutable(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, p := range []string{real, path} {
		for {
			info, err := os.Stat(p)
			if err != nil || info.Mode().Perm()&022 != 0 {
				return false
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || st.Uid != 0 {
				return false
			}
			if p == real && (!info.Mode().IsRegular() || info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || info.Mode().Perm()&0111 == 0) {
				return false
			}
			if p == "/" {
				break
			}
			p = filepath.Dir(p)
		}
	}
	return true
}
