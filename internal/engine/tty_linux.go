package engine

import (
	"errors"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// openTTY asks the kernel for a new terminal. screen is our side of it. keep holds the other side open until the program
// has taken it.
func openTTY(w Window) (screen, keep *os.File, path string, err error) {
	if screen, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0); err != nil {
		return nil, nil, "", err
	}
	var n int
	err = onFD(screen, func(fd int) (err error) {
		if n, err = unix.IoctlGetInt(fd, unix.TIOCGPTN); err != nil {
			return err
		}
		return unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0)
	})
	if err == nil {
		err = sizeTTY(screen, w)
	}
	if err == nil {
		path = "/dev/pts/" + strconv.Itoa(n)
		keep, err = os.OpenFile(path, os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		_ = screen.Close()
		return nil, nil, "", err
	}
	return screen, keep, path, nil
}

func sizeTTY(screen *os.File, w Window) error {
	return onFD(screen, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(w.Rows), Col: uint16(w.Cols)})
	})
}

func onFD(f *os.File, do func(fd int) error) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var did error
	if err := c.Control(func(fd uintptr) { did = do(int(fd)) }); err != nil {
		return err
	}
	return did
}

// gone is what the kernel answers when the last program has left a terminal.
func gone(err error) bool { return errors.Is(err, unix.EIO) }
