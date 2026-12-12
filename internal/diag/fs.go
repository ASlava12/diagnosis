package diag

import (
	"errors"
	"fmt"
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

// ReadFile reads a single file, resolving symlinks and enforcing roots.
func (s *SafeFS) ReadFile(p string) ([]byte, error) {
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
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%q is a directory", clean)
	}
	return os.ReadFile(resolved)
}

// ReadFileLimited reads at most max bytes after validating the path.
func (s *SafeFS) ReadFileLimited(p string, max int64) ([]byte, error) {
	b, err := s.ReadFile(p)
	if err != nil {
		return nil, err
	}
	if max > 0 && int64(len(b)) > max {
		return b[:max], nil
	}
	return b, nil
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
