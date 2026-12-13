//go:build !linux

package snapshot

import "os"

func unchanged(a, b os.FileInfo) bool { return false }
