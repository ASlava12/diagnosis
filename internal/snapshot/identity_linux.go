package snapshot

import (
	"os"
	"syscall"
)

func unchanged(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, valid := b.Sys().(*syscall.Stat_t)
	return ok && valid && os.SameFile(a, b) && x.Ctim == y.Ctim && x.Mtim == y.Mtim && x.Size == y.Size
}
