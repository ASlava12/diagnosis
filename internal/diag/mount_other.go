//go:build !linux

package diag

func isControllerMount(path, kind string) bool { return false }
