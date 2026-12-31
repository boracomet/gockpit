package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

// Term says where a terminal opens: in a website, in the home folder of an account, or as root of this server.
type Term struct {
	Site    int64  `json:"site,omitempty"`
	Account string `json:"account,omitempty"`
	Root    bool   `json:"root,omitempty"`
	Window
}

// Window is how many letters fit on a screen.
type Window struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

func (w Window) clean() Window { return Window{max(2, min(w.Cols, 1000)), max(1, min(w.Rows, 500))} }

// NoRoot is a file that only root can make. While it is there, nobody opens a terminal as root from the panel.
var NoRoot = filepath.Join(brand.Etc, "no-root-terminal")

const (
	termUnit  = brand.Bin + "-term-"
	mostTerms = 60
	termLife  = 12 * time.Hour
)

var errTerms = core.Conflict(core.T("Too many terminals are open on this server. Close one first.", "Bu sunucuda çok fazla terminal açık. Önce birini kapatın."))

type terms struct {
	mu   sync.Mutex
	open map[*wire.Stream]struct{}
	shut bool
	busy sync.WaitGroup
}

func (t *terms) add(s *wire.Stream) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.shut || len(t.open) >= mostTerms {
		return errTerms
	}
	if t.open == nil {
		t.open = map[*wire.Stream]struct{}{}
	}
	t.open[s] = struct{}{}
	t.busy.Add(1)
	return nil
}

func (t *terms) drop(s *wire.Stream) {
	t.mu.Lock()
	delete(t.open, s)
	t.mu.Unlock()
	t.busy.Done()
}

// end closes all terminals and waits until nothing of them runs any more.
func (t *terms) end() {
	t.mu.Lock()
	t.shut = true
	for s := range t.open {
		_ = s.Close()
	}
	t.mu.Unlock()
	t.busy.Wait()
}

// termRC is what bash reads first: the usual colours, and then what the person wrote themself.
const termRC = `[ -f /etc/bash.bashrc ] && . /etc/bash.bashrc
alias ls='ls --color=auto' grep='grep --color=auto' ll='ls -l'
[ -f ~/.bashrc ] && . ~/.bashrc
:
`

// ofSites is what the sites of an account have outside of its home folder: sockets and the log of their program.
func ofSites(all []core.Site, account string) (own string) {
	for _, s := range all {
		if s.Account == account {
			own += " -" + siteRun(s.ID) + " -" + siteLog(s.ID) + "/app.log"
		}
	}
	return own
}

// termArgs is what systemd-run gets. The terminal is a unit of its own: with the user, the slice and the sandbox of the
// website, so it can do what its commands and SSH can do and no more. When it ends, everything it started ends with it.
func termArgs(in *Term, unit, tty string) ([]string, error) {
	args := []string{"--quiet", "--collect", "--unit=" + unit, "--description=" + brand.Name + " terminal", "--service-type=exec",
		"-p", "StandardInput=tty", "-p", "StandardOutput=tty", "-p", "StandardError=tty", "-p", "TTYPath=" + tty,
		"-p", fmt.Sprintf("RuntimeMaxSec=%d", int(termLife.Seconds())), "-p", "TimeoutStopSec=3", "-p", "SendSIGHUP=yes",
		"-p", "OOMPolicy=continue", // a program that wants too much memory ends, the terminal stays
		"--setenv=TERM=xterm-256color", "--setenv=COLORTERM=truecolor", "--setenv=SHELL=/bin/bash"}
	if in.Root {
		if exists(NoRoot) {
			return nil, core.Conflict(core.Tf("Terminals as root are switched off on this server. Only root can allow them again, on the server itself: %s root-terminal on", "Bu sunucuda root terminali kapalı. Yalnızca root, sunucunun kendisinde yeniden açabilir: %s root-terminal on", brand.Bin))
		}
		// tmux and screen go on when the line breaks, as over SSH. An update of the system must not stop half way.
		return append(args, "-p", "KillMode=process", "--working-directory=/root", "--setenv=HOME=/root", "--setenv=USER=root", "--setenv=LOGNAME=root", "--setenv=LANG=C.UTF-8", "/bin/bash", "-l"), nil
	}
	rc := filepath.Join(brand.Etc, "terminal.rc")
	account, dir, props := in.Account, "", []string(nil)
	if in.Site != 0 {
		s, err := siteByID(in.Site)
		if err != nil {
			return nil, err
		}
		account, dir, props = s.Account, siteDir(&s), append(sandbox(&s), "BindReadOnlyPaths="+rc, "EnvironmentFile="+siteEtc(s.ID)+"/env")
	} else {
		if _, err := owned(account); err != nil {
			return nil, err
		}
		dir = home(account)
		all, err := loadAll[core.Site]("sites")
		if err != nil {
			return nil, err
		}
		props = lockedIn(account, dir+ofSites(all, account), rc)
		args = append(args, "--setenv=HOME="+dir, "--setenv=LANG=C.UTF-8", "--setenv=PATH=/usr/local/bin:/usr/bin:/bin")
	}
	if _, err := write(rc, termRC, 0o644); err != nil {
		return nil, err
	}
	args = append(args, "--uid="+account, "--gid="+account, "--slice="+slice(account), "--working-directory="+dir, "--setenv=USER="+account, "--setenv=LOGNAME="+account)
	for _, p := range props {
		if !strings.HasPrefix(p, "User=") && !strings.HasPrefix(p, "Group=") && !strings.HasPrefix(p, "Slice=") {
			args = append(args, "-p", p)
		}
	}
	return append(args, "/bin/bash", "--rcfile", rc, "-i"), nil
}

// term is one terminal, from the first packet to the last.
func (e *Engine) term(w http.ResponseWriter, r *http.Request) {
	var in Term
	s, err := wire.Accept(w, r, &in)
	if err != nil {
		slog.Warn("terminal refused", "err", err)
		return
	}
	defer s.Close()
	err = e.terms.add(s)
	if err == nil {
		defer e.terms.drop(s)
		err = runTerm(s, &in)
	}
	l := wire.Line{Done: true}
	if err != nil {
		slog.Warn("terminal failed", "err", err)
		l.Err = core.AsError(err)
	}
	_ = s.Say(wire.End, l)
}

func runTerm(s *wire.Stream, in *Term) error {
	if in.Root && (in.Site != 0 || in.Account != "") || !in.Root && (in.Site == 0) == (in.Account == "") {
		return core.ErrNotFound
	}
	ctx, cancel := context.WithCancel(context.Background()) // the request of a hijacked line has ended already
	defer cancel()
	screen, keep, tty, err := openTTY(in.Window.clean())
	if err != nil {
		return err
	}
	defer screen.Close()
	unit := termUnit + strings.ToLower(core.Secret(10)) + ".service"
	args, err := termArgs(in, unit, tty)
	if err == nil {
		start, stop := context.WithTimeout(ctx, 30*time.Second)
		err = run(start, "systemd-run", args...)
		stop()
	}
	_ = keep.Close() // from here on the screen is over when the last program has left it
	defer func() {
		_ = screen.Close() // the kernel tells the programs that their terminal is gone
		stop, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = systemctl(stop, "stop", unit)
	}()
	if err != nil {
		var te *toolError
		if errors.As(err, &te) {
			return (&core.Error{Status: 422, Code: "terminal", Msg: core.T("The terminal could not be opened on this server.", "Bu sunucuda terminal açılamadı.")}).With(err)
		}
		return err
	}
	if err := s.Say(wire.Open, struct{}{}); err != nil {
		return nil
	}
	go s.Keep(ctx)
	go func() { // what the person types
		defer screen.Close()
		for {
			kind, b, err := s.Read()
			if err != nil {
				return
			}
			switch kind {
			case wire.Data:
				if _, err := screen.Write(b); err != nil {
					return
				}
			case wire.Size:
				var w Window
				if json.Unmarshal(b, &w) == nil {
					_ = sizeTTY(screen, w.clean())
				}
			case wire.End:
				return
			}
		}
	}()
	// What the programs show. When nobody takes it they wait, as with every terminal.
	b := make([]byte, 16<<10)
	for {
		n, err := screen.Read(b)
		if n > 0 && s.Write(wire.Data, b[:n]) != nil {
			return nil
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) && !gone(err) {
				slog.Warn("terminal", "err", err)
			}
			return nil
		}
	}
}

// sweepTerms ends what an engine left behind that was killed.
func sweepTerms(ctx context.Context) {
	if err := systemctl(ctx, "stop", termUnit+"*.service"); err != nil && ctx.Err() == nil {
		slog.Warn("old terminals", "err", err)
	}
}
