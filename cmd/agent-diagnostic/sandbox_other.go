//go:build !linux || (!amd64 && !arm64)

package main

import "errors"

func lockDown() error {
	return errors.New("diagnosis requires Linux amd64 or arm64 with seccomp TSYNC")
}
