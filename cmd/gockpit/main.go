// The one program of the panel: the web part, the engine that runs as root, the command line and the terminal.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/foreign"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/pictures"
	"github.com/boracomet/gockpit/internal/web"
)

var locale = func() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			if strings.HasPrefix(v, "tr") {
				return "tr"
			}
			return "en"
		}
	}
	return "en"
}()

func tr(en, trText string) string {
	if locale == "tr" {
		return trText
	}
	return en
}

func say(en, trText string) error { return errors.New(tr(en, trText)) }

// flags are words that begin with --; the others are the arguments.
type flags struct {
	args []string
	opts map[string]string
}

func (f flags) get(k string) string { return f.opts[k] }
func (f flags) on(k string) bool    { _, ok := f.opts[k]; return ok }

var switches = []string{"json", "help", "yes", "files", "databases", "static", "other", "no-www", "drop-code", "invite", "safety", "remove", "temporary", "repair", "change", "look", "straight", "end", "lead", "settings", "standard", "off", "on", "backups", "anyway", "no-files", "all", "forget", "back", "tr", "en"} // these take no value, or on and off

func parse(args []string) (f flags) {
	f.opts = map[string]string{}
	for i := 0; i < len(args); i++ {
		k, ok := strings.CutPrefix(args[i], "--")
		if !ok || k == "" {
			f.args = append(f.args, args[i])
			continue
		}
		if name, v, has := strings.Cut(k, "="); has {
			f.opts[name] = v
		} else if i+1 == len(args) || strings.HasPrefix(args[i+1], "--") || slices.Contains(switches, k) && args[i+1] != "on" && args[i+1] != "off" {
			f.opts[k] = ""
		} else {
			i++
			f.opts[k] = args[i]
		}
	}
	return f
}

// staySmall is for the programs that run all the time beside the customers' sites, where memory counts more than speed. What
// a sign-in or a look at all sites needed for a moment goes back to the server soon.
func staySmall() {
	debug.SetGCPercent(50)
	go func() {
		for range time.Tick(3 * time.Minute) {
			debug.FreeOSMemory()
		}
	}()
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{} // the journal knows the time
		}
		return a
	}})))
	args := os.Args[1:]
	what := ""
	if len(args) > 0 {
		what, args = args[0], args[1:]
	}
	f := parse(args)
	if f.on("tr") {
		locale = "tr"
	} else if f.on("en") {
		locale = "en"
	}
	var err error
	switch what {
	case "serve":
		staySmall()
		err = serve(ctx, f)
	case "engine":
		staySmall()
		err = engine.Serve(ctx)
	case "relay":
		staySmall()
		err = engine.Relay(ctx, os.Args[2:])
	case pictures.Command:
		debug.SetGCPercent(50)
		err = pictures.Main(ctx, os.Args[2:])
	case "sendmail":
		err = sendmail(os.Args[2:])
	case "setup":
		err = setup(ctx, f)
	case "join":
		err = join(ctx, f)
	case "update":
		err = update(ctx, f)
	case "bridge":
		err = bridge.Run(args)
	case "unpack":
		err = foreign.Run(ctx, "/stage", os.Stdin, os.Stdout, func(s string) { fmt.Fprintln(os.Stderr, s) })
	case "restore":
		if lostServer(f) {
			err = restorePanel(ctx, f)
		} else {
			err = cli(ctx, what, f)
		}
	case "uninstall":
		err = uninstall(ctx)
	default:
		err = cli(ctx, what, f)
	}
	if err != nil {
		msg := err.Error()
		var e *core.Error
		if errors.As(err, &e) {
			msg = e.Msg.In(locale)
		}
		fmt.Fprintln(os.Stderr, "▲ "+msg)
		stop()
		os.Exit(1)
	}
}

func serve(ctx context.Context, f flags) error {
	port := 8443
	if p, err := strconv.Atoi(f.get("port")); err == nil {
		port = p
	}
	dir := brand.Lib
	if d := f.get("dir"); d != "" {
		dir = d
	}
	p, err := panel.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer p.DB.Close()
	s, err := web.New(p, "/usr/local/bin/"+brand.Bin, port)
	if err != nil {
		return err
	}
	go p.Tend(ctx)
	go p.Deliver(ctx)
	socket := brand.Own + "/panel.sock"
	if v := f.get("socket"); v != "" {
		socket = v
	}
	err = s.Serve(ctx, socket)
	p.Wait(20 * time.Second)
	return err
}
