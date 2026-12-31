package main

import (
	"os"
	"syscall"
)

func sameOwner(from, to *os.File) error {
	st, err := from.Stat()
	if err != nil {
		return err
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return to.Chown(int(s.Uid), int(s.Gid))
}
