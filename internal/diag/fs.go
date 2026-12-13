package diag

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// SafeFS selects the most specific root before resolving any symlinks.
// os.Root confines each lookup to that root, including directory traversal.
type SafeFS struct{ roots []string }

func NewSafeFS(roots ...string) *SafeFS {
	var dirs []string
	for _, dir := range roots {
		if filepath.IsAbs(dir) {
			dirs = append(dirs, filepath.Clean(dir))
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	return &SafeFS{roots: dirs}
}

var ErrPathNotAllowed = errors.New("path outside diagnostic roots")

func (s *SafeFS) root(path string) (*os.Root, string, error) {
	for _, base := range s.roots {
		rel, err := filepath.Rel(base, path)
		if err == nil && filepath.IsLocal(rel) {
			r, err := os.OpenRoot(base)
			return r, rel, err
		}
	}
	return nil, "", ErrPathNotAllowed
}

func (s *SafeFS) ReadFile(p string) ([]byte, error) { return s.ReadFileLimited(p, 8<<20) }

func (s *SafeFS) ReadFileLimited(p string, limit int64) ([]byte, error) {
	r, rel, err := s.root(p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if limit <= 0 {
		limit = 8 << 20
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

func (s *SafeFS) ReadDir(p string) ([]string, error) {
	r, rel, err := s.root(p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	entries, err := fs.ReadDir(r.FS(), rel)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

func (s *SafeFS) Glob(pattern string) ([]string, error) {
	r, rel, err := s.root(pattern)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	paths, err := fs.Glob(r.FS(), rel)
	for i, p := range paths {
		paths[i] = filepath.Join(r.Name(), p)
	}
	return paths, err
}

// readNames caps allocations before converting directory entries to records.
func (s *SafeFS) readNames(path string, limit int) ([]string, bool, error) {
	r, rel, err := s.root(path)
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	dir, err := r.Open(rel)
	if err != nil {
		return nil, false, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(limit + 1)
	if err != nil && err != io.EOF {
		return nil, false, err
	}
	truncated := len(names) > limit
	names = names[:min(len(names), limit)]
	sort.Strings(names)
	return names, truncated, nil
}
