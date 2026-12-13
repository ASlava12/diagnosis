package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
)

const Manifest = "/etc/diagnosis-utilities.sha256"
const maxExecutable = 256 << 20

func utilities() []string {
	paths := []string{LVM, Smartctl, NVMe, Sensors, IOStat, MPStat, VMStat, NUMAStat, LSCPU, LSBlk, Systemctl, Initctl}
	paths = slices.AppendSeq(paths, maps.Values(Utility))
	slices.Sort(paths)
	return slices.Compact(paths)
}

func digest(f *os.File) (string, error) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxExecutable {
		return "", ErrInvalid
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, maxExecutable+1)); err != nil || n != info.Size() {
		return "", ErrInvalid
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// PrintManifest reads only compiled-in paths. Only an administrator can
// install the resulting file, independently of any requests to the agent.
func PrintManifest(w io.Writer) error {
	for _, path := range utilities() {
		if !trustedPath(path) {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		hash, err := digest(f)
		f.Close()
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintf(w, "%s  %s\n", hash, path); err != nil {
			return err
		}
	}
	return nil
}

func pinnedHash(data, path string) string {
	var found string
	for line := range strings.SplitSeq(data, "\n") {
		if line == "" {
			continue
		}
		hash, name, ok := strings.Cut(line, "  ")
		if !ok || len(hash) != 64 {
			return ""
		}
		if name == path {
			if found != "" {
				return ""
			}
			found = hash
		}
	}
	return found
}

func expected(path string) string {
	info, err := os.Lstat(Manifest)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&022 != 0 || info.Size() > 8192 {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 {
		return ""
	}
	b, err := os.ReadFile(Manifest)
	if err != nil {
		return ""
	}
	return pinnedHash(string(b), path)
}

// OpenVerified returns the same descriptor that was hashed. The collector
// passes that descriptor through exec so a path replacement cannot select
// another executable after verification.
func OpenVerified(path string) *os.File {
	if !slices.Contains(utilities(), path) || !trustedPath(path) {
		return nil
	}
	want := expected(path)
	if want == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	sum, err := digest(f)
	if err == nil && sum == want {
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			return f
		}
	}
	f.Close()
	return nil
}

// Only the read-only agent uses this cache. The collector always hashes
// the descriptor anew. Cache keys are restricted to the fixed inventory.
type verifiedEntry struct {
	info os.FileInfo
	pin  string
}

var verified sync.Map

func TrustedExecutable(path string) bool {
	if !slices.Contains(utilities(), path) || !trustedPath(path) {
		return false
	}
	pin := expected(path)
	info, err := os.Stat(path)
	if err != nil || pin == "" {
		return false
	}
	if cached, ok := verified.Load(path); ok {
		entry := cached.(verifiedEntry)
		if entry.pin == pin && unchanged(entry.info, info) {
			return true
		}
	}
	f := OpenVerified(path)
	if f == nil {
		return false
	}
	actual, err := f.Stat()
	f.Close()
	if err != nil || !os.SameFile(info, actual) || expected(path) != pin {
		return false
	}
	verified.Store(path, verifiedEntry{actual, pin})
	return true
}
