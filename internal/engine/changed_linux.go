package engine

import (
	"io/fs"
	"syscall"
	"time"
)

// changed is when a file came here or was last touched. Unlike its own time nobody can set it.
func changed(st fs.FileInfo) time.Time {
	if x, ok := st.Sys().(*syscall.Stat_t); ok {
		return time.Unix(x.Ctim.Unix())
	}
	return st.ModTime()
}
