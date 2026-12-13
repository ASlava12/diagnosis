package poc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ASlava12/diagnosis/internal/diag"
)

func TestReadProcCannotEscapeIntoEtcViaSymlink(t *testing.T) {
	base := t.TempDir()
	procDir := filepath.Join(base, "proc")
	etcDir := filepath.Join(base, "etc")
	if err := os.MkdirAll(filepath.Join(procDir, "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(etcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := "root:$y$j9T$SALT$HASH:20782:0:99999:7:::"
	if err := os.WriteFile(filepath.Join(etcDir, "shadow"), []byte(secret), 0o640); err != nil {
		t.Fatal(err)
	}
	// proc/1/root -> base  (models /proc/1/root -> /)
	if err := os.Symlink(base, filepath.Join(procDir, "1", "root")); err != nil {
		t.Fatal(err)
	}

	sfs := diag.NewSafeFS(procDir, etcDir) // the same shared-roots model as production

	// What a "proc-scoped" caller asks for: proc/1/root/etc/shadow
	target := filepath.Join(procDir, "1", "root", "etc", "shadow")
	if _, err := sfs.ReadFile(target); err == nil {
		t.Fatal("cross-root symlink was followed")
	}
}
