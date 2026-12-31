//go:build !linux

package files

import "os"

func harden() {}

func piece(_ *os.File, at, size int64) (from, to int64) { return at, size }
