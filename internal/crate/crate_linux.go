package crate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// inner is the first word of the second half, which runs as the customer already.
const inner = "inside"

// Run is "gockpit crate FILE", or "-" when the wishes come over the input. It runs as root for a moment.
func Run(args []string) error {
	if len(args) != 1 {
		return errors.New("crate: this is for the engine")
	}
	if args[0] == inner {
		return inside()
	}
	if args[0] == Owners {
		return giveBack(".", os.Stdin)
	}
	c, in, err := wishes(args[0])
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	x := exec.Command("/proc/self/exe", "crate", inner)
	x.Stdin, x.Stdout, x.Stderr = in, os.Stdout, os.Stderr
	if c.Runs != "" {
		x.Stdout = nil // podman writes the number of the container there, and the log is for what the program says
	}
	x.ExtraFiles = []*os.File{r}
	var up, upIn *os.File
	if len(c.Fleet) > 0 {
		if up, upIn, err = os.Pipe(); err != nil {
			return err
		}
		defer up.Close()
		x.ExtraFiles = append(x.ExtraFiles, upIn)
	}
	x.Env = c.Env
	x.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: c.UID, Size: 1}, {ContainerID: 1, HostID: c.From, Size: c.Size}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: c.GID, Size: 1}, {ContainerID: 1, HostID: c.From, Size: c.Size}},
		GidMappingsEnableSetgroups: true,
		Credential:                 &syscall.Credential{},
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	if err := x.Start(); err != nil {
		return err
	}
	_ = r.Close()
	if err := errors.Join(json.NewEncoder(w).Encode(c), w.Close()); err != nil {
		return err
	}
	go func() {
		for s := range stop {
			_ = x.Process.Signal(s)
		}
	}()
	if len(c.Fleet) > 0 {
		_ = upIn.Close()
		if n, _ := up.Read(make([]byte, 1)); n == 1 { // the door is there, and the one that looks after all of them goes on alone
			open(c.Door)
			return tell(os.Getenv("NOTIFY_SOCKET"), x.Process.Pid)
		}
	}
	err = x.Wait()
	var e *exec.ExitError
	if errors.As(err, &e) {
		os.Exit(max(e.ExitCode(), 1)) // the program said why
	}
	if err != nil || c.Door == 0 {
		return err
	}
	keeper := open(c.Door)
	if keeper == 0 {
		return errors.New("crate: the container ended at once")
	}
	return tell(os.Getenv("NOTIFY_SOCKET"), keeper)
}

// open makes the door wide and finds the conmon of the container.
func open(door int) (keeper int) {
	for _, pid := range neighbours() {
		switch b, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm")); strings.TrimSpace(string(b)) {
		case "conmon":
			keeper = pid
		case "slirp4netns":
			if err := widen(pid, door); err != nil {
				fmt.Fprintln(os.Stderr, "crate: many visitors at once have to wait in line:", err)
			}
		}
	}
	return keeper
}

// wishes reads what is wanted. When it comes over the input, what follows after the first line is for the program itself.
func wishes(name string) (c Crate, in *os.File, err error) {
	if name != "-" {
		f, err := os.Open(name)
		if err != nil {
			return c, nil, err
		}
		defer f.Close()
		c, err = read(f)
		return c, nil, err
	}
	// Byte by byte: whatever is read too much would be missing later.
	var line []byte
	for one := make([]byte, 1); ; {
		if _, err := io.ReadFull(os.Stdin, one); err != nil {
			return c, nil, err
		}
		if one[0] == '\n' {
			break
		}
		if line = append(line, one[0]); len(line) > 1<<20 {
			return c, nil, errors.New("crate: too long")
		}
	}
	c, err = read(strings.NewReader(string(line)))
	return c, os.Stdin, err
}

// neighbours are the processes of the same service.
func neighbours() (pids []int) {
	b, _ := os.ReadFile("/proc/self/cgroup")
	_, group, _ := strings.Cut(strings.TrimSpace(string(b)), "::")
	b, _ = os.ReadFile(filepath.Join("/sys/fs/cgroup", group, "cgroup.procs"))
	for _, s := range strings.Fields(string(b)) {
		if pid, err := strconv.Atoi(s); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// widen lets more than one visitor wait at the door of a container. slirp4netns asks the kernel for a line of one, and
// whoever finds it taken tries again after 1, 3, 7 … seconds. The other way of podman to open a port needs 20 MB more.
func widen(pid, port int) error {
	p, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return err
	}
	defer unix.Close(p)
	for n := 3; n < 64; n++ {
		fd, err := unix.PidfdGetfd(p, n, 0)
		if errors.Is(err, unix.EBADF) {
			continue
		}
		if err != nil {
			return err
		}
		a, _ := unix.Getsockname(fd)
		if a, ok := a.(*unix.SockaddrInet4); ok && a.Port == port && a.Addr == [4]byte{127, 0, 0, 1} {
			err = unix.Listen(fd, 512)
			_ = unix.Close(fd)
			return err
		}
		_ = unix.Close(fd)
	}
	return errors.New("no door")
}

// tell makes another program of the same service the one systemd looks after.
func tell(socket string, pid int) error {
	if socket == "" {
		return nil
	}
	if s, ok := strings.CutPrefix(socket, "@"); ok {
		socket = "\x00" + s
	}
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := fmt.Fprintf(c, "MAINPID=%d\nREADY=1", pid); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond) // so that it is read before this program is gone
	return nil
}

// inside runs as the customer, who is root among the own users here. It lays out what the program needs and becomes it.
func inside() error {
	f := os.NewFile(3, "crate")
	c, err := read(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("mounts of its own: %w", err)
	}
	if c.Runs != "" {
		if err := sweep(c.Runs); err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(c.Folder)
	if err != nil {
		return err
	}
	if err := root.MkdirAll(Temp, 0o700); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", Shelf, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "mode=0700"); err != nil {
		return fmt.Errorf("shelf: %w", err)
	}
	for i, name := range c.Lends {
		if err := lend(root, name, filepath.Join(Shelf, strconv.Itoa(i))); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	for i, v := range c.Envs {
		if err := os.WriteFile(Shelf+"/env"+strconv.Itoa(i), []byte(v), 0o600); err != nil {
			return err
		}
	}
	if err := errors.Join(os.WriteFile(Shelf+"/env", []byte(c.Vars), 0o600), os.WriteFile(Shelf+"/login", []byte(c.Login), 0o600), root.Close(), os.Chdir(c.Folder)); err != nil {
		return err
	}
	if old, _ := os.ReadDir(filepath.Join(c.Folder, Store, "overlay-containers")); len(c.Clear) > 0 && len(old) > 1 {
		// Those that shared a network hold on to each other, and the first one could not take the place of its old self.
		// Nothing of them runs any more, and what they wrote is thrown away with every start anyway.
		x := exec.Command(c.Clear[0], c.Clear[1:]...)
		x.Env, x.Stderr = c.Env, os.Stderr
		if err := x.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "crate: old containers stay:", err)
		}
	}
	if len(c.Fleet) > 0 {
		unix.CloseOnExec(4)
		return sail(c, os.NewFile(4, "up"))
	}
	name, err := exec.LookPath(c.Args[0])
	if err != nil {
		return err
	}
	return syscall.Exec(name, c.Args, c.Env)
}

// sweep empties the folder of the running state, as after a start of the server. Podman trusts what stands there and
// would wait for a container that was killed together with everything that looked after it.
func sweep(dir string) error {
	list, err := os.ReadDir(dir)
	for _, d := range list {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, d.Name())))
	}
	return err
}

// lend makes a folder or a file of the site appear at another place.
func lend(root *os.Root, name, at string) error {
	f, dir, err := take(root, name)
	if err != nil {
		return err
	}
	defer f.Close()
	if dir {
		err = os.Mkdir(at, 0o700)
	} else {
		err = os.WriteFile(at, nil, 0o600)
	}
	if err != nil {
		return err
	}
	return unix.Mount("/proc/self/fd/"+strconv.Itoa(int(f.Fd())), at, "", unix.MS_BIND, "")
}
