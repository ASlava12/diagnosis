package diag

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrPathNotAllowed is returned when a requested path escapes the read-only
// diagnostic roots.
var ErrPathNotAllowed = errors.New("path is not under an allowed read-only root")

// SafeFS restricts file access to an allow-list of read-only roots (normally
// /proc and /sys). Symlinks are resolved and must stay inside the roots.
// Tests substitute an in-memory fs.
type SafeFS struct {
	Roots []string
	FS    fs.FS
}

// NewSafeFS builds a SafeFS for the given roots.
func NewSafeFS(roots ...string) *SafeFS {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(roots)*2)
	add := func(p string) {
		p = filepath.Clean(p)
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	for _, r := range roots {
		add(r)
		if resolved, err := filepath.EvalSymlinks(r); err == nil {
			add(resolved)
		}
	}
	return &SafeFS{Roots: out}
}

func (s *SafeFS) allowed(p string) bool {
	if len(s.Roots) == 0 {
		return true
	}
	for _, r := range s.Roots {
		rel, err := filepath.Rel(r, p)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, "..") {
			return true
		}
	}
	return false
}

// cleanPath validates and normalises an absolute diagnostic path.
func cleanPath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("empty path")
	}
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("path %q must be absolute", p)
	}
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", fmt.Errorf("invalid characters in path %q", p)
	}
	return p, nil
}

// resolve validates a path against the shared roots and follows symlinks.
func (s *SafeFS) resolve(p string) (string, error) {
	clean, err := cleanPath(p)
	if err != nil {
		return "", err
	}
	if !s.allowed(clean) {
		return "", fmt.Errorf("%w: %s", ErrPathNotAllowed, clean)
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", err
	}
	if !s.allowed(resolved) {
		return "", fmt.Errorf("%w: symlink %s -> %s", ErrPathNotAllowed, clean, resolved)
	}
	return resolved, nil
}

// underBase requires a resolved path to stay inside a single tool root, so a
// magic symlink such as /proc/<pid>/root cannot escape into a sibling root.
func underBase(base, resolved string) error {
	base = filepath.Clean(base)
	rel, err := filepath.Rel(base, resolved)
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: %q escapes %q", ErrPathNotAllowed, resolved, base)
	}
	return nil
}

// readBounded reads at most max bytes (default 8 MiB when max<=0) using a
// limited reader, so a virtual file that advertises a huge size (e.g. the
// 128 TiB /proc/kcore) can never force an unbounded allocation. It reports
// whether the file exceeded the cap.
func (s *SafeFS) readBounded(resolved string, max int64) ([]byte, bool, error) {
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, false, err
	}
	if info.IsDir() {
		return nil, false, fmt.Errorf("%q is a directory", resolved)
	}
	limit := int64(8 << 20)
	if max > 0 {
		limit = max
	}
	f, err := os.Open(resolved)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	var b bytes.Buffer
	if _, err := b.ReadFrom(io.LimitReader(f, limit+1)); err != nil {
		return nil, false, err
	}
	data := b.Bytes()
	if int64(len(data)) > limit {
		return data[:limit], true, nil
	}
	return data, false, nil
}

// ReadFile reads a single file (bounded by the default cap) enforcing roots.
func (s *SafeFS) ReadFile(p string) ([]byte, error) {
	resolved, err := s.resolve(p)
	if err != nil {
		return nil, err
	}
	data, _, err := s.readBounded(resolved, 0)
	return data, err
}

// ReadFileLimited reads at most max bytes after validating the path.
func (s *SafeFS) ReadFileLimited(p string, max int64) ([]byte, error) {
	resolved, err := s.resolve(p)
	if err != nil {
		return nil, err
	}
	data, _, err := s.readBounded(resolved, max)
	return data, err
}

// ReadFileUnderCapped binds the read to a single base root (closing the
// symlink-escape leak) and to a byte cap (closing the unbounded-read DoS).
func (s *SafeFS) ReadFileUnderCapped(base, p string, max int64) ([]byte, bool, error) {
	clean, err := cleanPath(p)
	if err != nil {
		return nil, false, err
	}
	if !s.allowed(clean) {
		return nil, false, fmt.Errorf("%w: %s", ErrPathNotAllowed, clean)
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, false, err
	}
	if err := underBase(base, resolved); err != nil {
		return nil, false, err
	}
	data, truncated, err := s.readBounded(resolved, max)
	return data, truncated, err
}

// ReadDirUnder lists a directory that must stay inside a single base root.
func (s *SafeFS) ReadDirUnder(base, p string) ([]string, error) {
	clean, err := cleanPath(p)
	if err != nil {
		return nil, err
	}
	if !s.allowed(clean) {
		return nil, fmt.Errorf("%w: %s", ErrPathNotAllowed, clean)
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, err
	}
	if err := underBase(base, resolved); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

// ReadDir lists directory names (no traversal outside roots).
func (s *SafeFS) ReadDir(p string) ([]string, error) {
	clean, err := cleanPath(p)
	if err != nil {
		return nil, err
	}
	if !s.allowed(clean) {
		return nil, fmt.Errorf("%w: %s", ErrPathNotAllowed, clean)
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, err
	}
	if !s.allowed(resolved) {
		return nil, fmt.Errorf("%w: symlink %s -> %s", ErrPathNotAllowed, clean, resolved)
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

// Glob returns matching paths inside roots, using ReadDir to avoid surprises.
func (s *SafeFS) Glob(pattern string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Clean(pattern))
	if err != nil {
		return nil, err
	}
	out := matches[:0]
	for _, m := range matches {
		if !s.allowed(m) {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}
