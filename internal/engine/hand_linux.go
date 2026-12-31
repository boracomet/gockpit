package engine

import (
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// hand gives one file to somebody. It holds the file itself and not its name while it looks and changes, so nobody can
// put another one in its place. No FileInfo comes back for what is left alone.
func hand(in *os.Root, name string, uid, gid int, top fs.FileInfo) (changed bool, st fs.FileInfo, err error) {
	f, err := in.OpenFile(name, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false, nil, err
	}
	defer f.Close()
	if st, err = f.Stat(); err != nil {
		return false, nil, err
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	home, ok2 := top.Sys().(*syscall.Stat_t)
	plain := st.IsDir() || st.Mode().IsRegular() || st.Mode().Type() == fs.ModeSymlink // no device, whoever put it there
	if !ok || !ok2 || !plain || s.Dev != home.Dev || !st.IsDir() && s.Nlink != 1 {
		return false, nil, nil
	}
	if int(s.Uid) == uid && int(s.Gid) == gid {
		return false, st, nil
	}
	return true, st, unix.Fchownat(int(f.Fd()), "", uid, gid, unix.AT_EMPTY_PATH)
}
