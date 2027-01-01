// The one program of the panel: the web part, the engine that runs as root, the command line and the terminal.
package main

import (
	"cmp"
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
	"github.com/boracomet/gockpit/internal/builder"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/crate"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/foreign"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/pictures"
	"github.com/boracomet/gockpit/internal/web"
)

var locale = func() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return cmp.Or(core.Locale(v), "en")
		}
	}
	return "en"
}()

func tr(en, trText string) string { return core.T(en, trText).In(locale) }

func say(en, trText string) error { return errors.New(tr(en, trText)) }

// flags are words that begin with --; the others are the arguments.
type flags struct {
	args  []string
	opts  map[string]string
	every map[string][]string // for what can be there more than once
}

func (f flags) get(k string) string { return f.opts[k] }
func (f flags) on(k string) bool    { _, ok := f.opts[k]; return ok }

var switches = []string{"json", "help", "yes", "files", "databases", "static", "other", "no-www", "drop-code", "replace", "invite", "safety", "remove", "temporary", "repair", "change", "look", "straight", "end", "lead", "settings", "standard", "off", "on", "backups", "anyway", "no-files", "all", "forget", "back", "no-logo", "forever", "deep", "usual", "keep", "clear", "no-key", "wait", "off", "trash", "publish", "again", "forms", "tr", "de", "es", "en", "read"} // these take no value, or on and off

// bare tells whether an option stands alone before the next word. --databases deletes them with a site, and with a number it
// is the limit of a package. --keep leaves records alone, and with a number it says how many backups stay. --remove takes
// people off a mailing list when an address follows, and a message of a visitor when its number does.
func bare(k, next string) bool {
	if _, err := strconv.Atoi(next); err == nil && (k == "databases" || k == "keep") {
		return false
	}
	if k == "remove" && (strings.Contains(next, "@") || builder.IsMessage(next+".json")) {
		return false
	}
	return strings.HasPrefix(next, "--") || slices.Contains(switches, k) && next != "on" && next != "off"
}

func parse(args []string) (f flags) {
	f.opts, f.every = map[string]string{}, map[string][]string{}
	set := func(k, v string) { f.opts[k], f.every[k] = v, append(f.every[k], v) }
	for i := 0; i < len(args); i++ {
		k, ok := strings.CutPrefix(args[i], "--")
		if !ok || k == "" {
			f.args = append(f.args, args[i])
			continue
		}
		if name, v, has := strings.Cut(k, "="); has {
			set(name, v)
		} else if i+1 == len(args) || bare(k, args[i+1]) {
			set(k, "")
		} else {
			i++
			set(k, args[i])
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
	for _, l := range core.Languages {
		if f.on(l.Code) {
			locale = l.Code
			break
		}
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
	case "crate":
		err = crate.Run(os.Args[2:])
	case pictures.Command:
		debug.SetGCPercent(50)
		err = pictures.Main(ctx, os.Args[2:])
	case "keeper":
		debug.SetGCPercent(50)
		slog.SetDefault(slog.New(slog.DiscardHandler)) // its mistakes are answers, and the names in them belong to the customer
		err = files.Serve(ctx, strings.Join(os.Args[2:], " "))
	case "sendmail":
		err = sendmail(os.Args[2:])
	case "list-letter":
		os.Exit(listLetter(os.Args[2:]))
	case "list-people":
		err = listPeople()
	case "mailbox-notes":
		err = mailboxNotes(ctx, os.Args[2:])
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
	case "database-step":
		err = databaseStep(ctx, f)
	default:
		err = cli(ctx, what, f)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "▲ "+inWords(err))
		stop()
		os.Exit(1)
	}
}

func inWords(err error) string {
	var e *core.Error
	if errors.As(err, &e) {
		return e.Msg.In(locale)
	}
	return err.Error()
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
