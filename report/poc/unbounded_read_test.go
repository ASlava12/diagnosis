// PoC (finding 001, FIXED): read_proc / read_sys used to ignore the byte cap
// until AFTER the whole file was in memory, so a sparse pseudo-file (e.g.
// /proc/kcore, 128 TiB on the live host) forced an unbounded allocation and
// killed the server (Go runtime "out of memory"). SafeFS now reads through
// io.LimitReader, so this test is a regression guard that the cap is enforced
// DURING the read.
//
// This is a deterministic, machine-independent version: we model /proc/kcore
// as a 512 MiB SPARSE file whose st_size is 512 MiB but whose on-disk bytes
// are 1. os.ReadFile sees st_size=512 MiB and allocates ~512 MiB even though
// the caller asked for 16 bytes.
//
//	cd report/poc && go test -run TestReadFileLimited -v
package poc

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ASlava12/diagnosis/internal/diag"
)

func TestReadFileLimitedIgnoresCapForSparseFile(t *testing.T) {
	dir := t.TempDir()
	const declared = 512 << 20 // 512 MiB, sparse (only 1 byte actually on disk)
	f := filepath.Join(dir, "kcore")
	fh, err := os.Create(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(declared); err != nil {
		t.Fatal(err)
	}
	if _, err := fh.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}

	sfs := diag.NewSafeFS(dir)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	b, err := sfs.ReadFileLimited(f, 16)
	if err != nil {
		t.Fatal(err)
	}

	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc

	t.Logf("returned bytes          = %d (cap was 16)", len(b))
	t.Logf("declared on-disk size   = %d MiB (sparse; only 1 byte really exists)", declared>>20)
	t.Logf("process allocated       = %d MiB during ReadFileLimited", allocated>>20)

	// FIXED behaviour: allocation must stay near the cap, NOT the file size.
	if allocated >= declared/2 {
		t.Fatalf("regression: cap NOT enforced during read; allocated=%d MiB ~ file=%d MiB",
			allocated>>20, declared>>20)
	}
	if len(b) != 16 {
		t.Fatalf("expected exactly 16 bytes, got %d", len(b))
	}
	t.Logf("CONFIRMED FIXED: 16-byte cap bounded memory; allocated=%d KiB (file is %d MiB)", allocated>>10, declared>>20)
}
