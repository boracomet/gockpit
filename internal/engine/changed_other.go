//go:build !linux

package engine

import (
	"io/fs"
	"time"
)

func changed(st fs.FileInfo) time.Time { return st.ModTime() }
