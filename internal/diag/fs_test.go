package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTextBoundsAndIsolation(t *testing.T) {
	s, root := newTestService(t)
	path := filepath.Join(s.BaseProc, "status")
	data := strings.Repeat("x", 1<<20)
	writeFile(t, path, data+"outside")
	first := s.readTrim(path)
	if first != data {
		t.Fatal("unexpected size", len(first))
	}
	writeFile(t, path, "short\xff\n\x00")
	if s.readTrim(path) != "short\ufffd" || first != data {
		t.Fatal("buffer reuse changed result or text normalization")
	}
	outside := filepath.Join(root, "other")
	writeFile(t, outside, "outside")
	link := filepath.Join(s.BaseProc, "link")
	if err := os.Symlink("../other", link); err != nil {
		t.Fatal(err)
	}
	if s.readTrim(link) != "" {
		t.Fatal("followed a symlink outside proc")
	}
}
