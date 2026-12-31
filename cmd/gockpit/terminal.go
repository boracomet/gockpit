package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/coder/websocket"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

func openTerminal(c *cmd) error {
	at := "/terminal/open"
	switch {
	case c.on("server"):
		n, err := c.server()
		if err != nil {
			return err
		}
		at = "/servers/" + id(n) + "/terminal/open"
	case c.on("account"):
		p, err := c.person(c.get("account"))
		if err != nil {
			return err
		}
		at += "?" + url.Values{"user": {id(p.ID)}}.Encode()
	case len(c.args) > 0:
		s, err := c.site(c.args[0])
		if err != nil {
			return err
		}
		at = "/sites/" + id(s.ID) + "/terminal/open"
	}
	return c.sit(at, os.Stdin, os.Stdout)
}

// sit connects this terminal with one of the panel until it ends. Without a real terminal it takes lines from a file or
// a pipe, and ends with them.
func (c *cmd) sit(at string, in, out *os.File) error {
	ctx, cancel := context.WithCancel(c)
	defer cancel()
	w, err := c.Line(ctx, at)
	if err != nil {
		return err
	}
	defer func() { _ = w.CloseNow() }()
	real := term.IsTerminal(in.Fd()) && term.IsTerminal(out.Fd())
	size := func() engine.Window {
		if real {
			if cols, rows, err := term.GetSize(out.Fd()); err == nil {
				return engine.Window{Cols: cols, Rows: rows}
			}
		}
		return engine.Window{Cols: 120, Rows: 40}
	}
	tell := func(v any) {
		b, _ := json.Marshal(v)
		_ = w.Write(ctx, websocket.MessageText, b)
	}
	tell(size())
	if real {
		old, err := term.MakeRaw(in.Fd())
		if err != nil {
			return err
		}
		defer func() { _ = term.Restore(in.Fd(), old) }()
		turned := make(chan os.Signal, 1)
		signal.Notify(turned, syscall.SIGWINCH)
		defer signal.Stop(turned)
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-turned:
					tell(size())
				}
			}
		}()
	}
	open := make(chan struct{})
	go func() {
		select { // what is typed before belongs to this side
		case <-ctx.Done():
			return
		case <-open:
		}
		b := make([]byte, 4<<10)
		for {
			n, err := in.Read(b)
			if n > 0 && w.Write(ctx, websocket.MessageBinary, b[:n]) != nil {
				return
			}
			if errors.Is(err, io.EOF) {
				// The end of the input is Ctrl+D, and a terminal forgets it when no program is reading at that moment.
				for w.Write(ctx, websocket.MessageBinary, []byte{4}) == nil && ctx.Err() == nil {
					time.Sleep(500 * time.Millisecond)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		kind, b, err := w.Read(ctx)
		if err != nil {
			if c.Err() != nil {
				return c.Err()
			}
			return say("The connection was lost.", "Bağlantı koptu.")
		}
		if kind == websocket.MessageBinary {
			if _, err := out.Write(b); err != nil {
				return err
			}
			tell(map[string]int{"took": len(b)})
			continue
		}
		var m struct {
			Open  string `json:"open"`
			End   string `json:"end"`
			Error bool   `json:"error"`
		}
		_ = json.Unmarshal(b, &m)
		if m.Open != "" {
			close(open)
		}
		if m.End != "" {
			if m.Error {
				return errors.New(m.End)
			}
			return nil
		}
	}
}

func accountTerminal(c *cmd) error {
	if len(c.args) < 2 || c.args[1] != "on" && c.args[1] != "off" {
		return say("Write on or off.", "on ya da off yazın.")
	}
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/terminal", map[string]bool{"on": c.args[1] == "on"}))
}

// rootTerminal does not ask the panel: whoever has taken over the panel must not be able to change this.
func rootTerminal(c *cmd) error {
	if len(c.args) > 0 {
		switch c.args[0] {
		case "on":
			if err := os.Remove(engine.NoRoot); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		case "off":
			if err := os.MkdirAll(brand.Etc, 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(engine.NoRoot, []byte("The panel may not open terminals as root on this server.\n"), 0o644); err != nil {
				return err
			}
		default:
			return say("Write on or off.", "on ya da off yazın.")
		}
	}
	_, err := os.Stat(engine.NoRoot)
	text := core.T("Administrators may open a terminal as root of this server, after their password.", "Yöneticiler, parolalarını girince bu sunucuda root terminali açabilir.")
	if err == nil {
		text = core.T("Nobody can open a terminal as root of this server from the panel.", "Bu sunucuda panelden kimse root terminali açamaz.")
	}
	fmt.Println(text.In(locale))
	return nil
}
