//go:build !linux

package main

import "errors"

func dropCapabilities() error { return errors.New("hardware collection requires Linux") }
