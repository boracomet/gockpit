//go:build !linux

package engine

import (
	"io/fs"
	"os"
)

func hand(*os.Root, string, int, int, fs.FileInfo) (bool, fs.FileInfo, error) {
	return false, nil, errLinux
}
