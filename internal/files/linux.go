//go:build linux

package files

import (
	"os"

	"golang.org/x/sys/unix"
)

// harden keeps other programs of the same customer from looking into this one or steering it.
func harden() { _ = unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }

// piece finds the next part of a file that is really there. The rest are holes, which take no space.
func piece(f *os.File, at, size int64) (from, to int64) {
	from, err := unix.Seek(int(f.Fd()), at, unix.SEEK_DATA)
	if err == unix.ENXIO {
		return size, size
	}
	if err != nil {
		return at, size
	}
	if to, err = unix.Seek(int(f.Fd()), from, unix.SEEK_HOLE); err != nil {
		to = size
	}
	return min(from, size), min(to, size)
}
