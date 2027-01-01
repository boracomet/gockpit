package crate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// How long a container that ended waits for its next start, and how long it gets for its end.
const (
	firstWait, lastWait = 2 * time.Second, 30 * time.Second
	goodbye             = 8 * time.Second
)

// sail starts several containers and looks after them until the service ends. The first one holds the network all of them
// share, so when it ends, everything ends and systemd starts it anew. Any other starts again alone: a program that is there
// before its database must not take the database down with it.
func sail(c Crate, up *os.File) error {
	debug.SetGCPercent(20) // it sleeps nearly always
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	type end struct{ who, pid int }
	ended := make(chan end, len(c.Fleet))
	again := make(chan int, len(c.Fleet))
	pids, began, waits := make([]int, len(c.Fleet)), make([]time.Time, len(c.Fleet)), make([]time.Duration, len(c.Fleet))

	start := func(i int) error {
		_ = os.Remove(c.Fleet[i].Pid)
		x := exec.Command(c.Fleet[i].Args[0], c.Fleet[i].Args[1:]...)
		x.Env, x.Stderr, x.Dir = c.Env, os.Stderr, c.Folder
		x.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := x.Run(); err != nil {
			return err
		}
		b, err := os.ReadFile(c.Fleet[i].Pid)
		if err != nil {
			return err
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || pid < 2 {
			return errors.New("crate: nobody looks after the container")
		}
		pids[i], began[i] = pid, time.Now()
		go func() {
			gone(pid, -1)
			ended <- end{i, pid}
		}()
		return nil
	}
	later := func(i int) {
		if time.Since(began[i]) > time.Minute || waits[i] == 0 {
			waits[i] = firstWait
		} else {
			waits[i] = min(waits[i]*2, lastWait)
		}
		pids[i] = 0
		time.AfterFunc(waits[i], func() { again <- i })
	}

	if err := start(0); err != nil {
		return fmt.Errorf("crate: the first container does not start: %w", err)
	}
	for i := 1; i < len(c.Fleet); i++ {
		if err := start(i); err != nil {
			fmt.Fprintln(os.Stderr, "crate:", err)
			began[i] = time.Now()
			later(i)
		}
	}
	if _, err := up.Write([]byte{1}); err != nil {
		return err
	}
	_ = up.Close()

	for {
		select {
		case <-stop:
			for i := len(pids) - 1; i >= 0; i-- { // the program first, its database last
				if pids[i] == 0 {
					continue
				}
				if unix.Kill(pids[i], signalOf(c.Fleet[i].Signal)) == nil {
					gone(pids[i], goodbye)
				}
			}
			return nil
		case e := <-ended:
			if e.pid != pids[e.who] {
				continue
			}
			if e.who == 0 {
				return errors.New("crate: the container that holds the network ended")
			}
			later(e.who)
		case i := <-again:
			if err := start(i); err != nil {
				fmt.Fprintln(os.Stderr, "crate:", err)
				began[i] = time.Now()
				later(i)
			}
		}
	}
}

func signalOf(name string) syscall.Signal {
	switch name { // conmon passes on these and no other
	case "SIGINT":
		return syscall.SIGINT
	case "SIGQUIT":
		return syscall.SIGQUIT
	}
	return syscall.SIGTERM
}

// gone waits for the end of a process that is no child of this one. Less than 0 is for ever.
func gone(pid int, most time.Duration) {
	p, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return
	}
	defer unix.Close(p)
	end := time.Now().Add(most)
	for {
		left := -1
		if most >= 0 {
			left = max(int(time.Until(end).Milliseconds()), 0)
		}
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(p), Events: unix.POLLIN}}, left)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if n > 0 || err != nil || most >= 0 {
			return
		}
	}
}
