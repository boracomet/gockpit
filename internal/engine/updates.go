package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/release"
)

// Updates of the system: what waits, installing it, and security updates that install themselves.

// Update is a package with a newer version.
type Update struct {
	Name   string `json:"name"`
	From   string `json:"from"`
	To     string `json:"to"`
	Safety bool   `json:"safety"` // closes a security hole
}

type Updates struct {
	List    []Update `json:"list"`
	Looked  int64    `json:"looked"`  // when the package lists were fetched last
	Restart bool     `json:"restart"` // a new kernel waits for a restart
	Auto    bool     `json:"auto"`    // security updates install themselves at night
	Self    Self     `json:"self"`
}

// Self is what there is to know about the version of the panel itself.
type Self struct {
	Now    string     `json:"now"`
	New    string     `json:"new,omitempty"`
	Date   string     `json:"date,omitempty"`
	Safety bool       `json:"safety,omitempty"`
	Notes  core.Text  `json:"notes"`
	Error  *core.Text `json:"error,omitempty"` // why nobody knows whether there is a newer one
	Auto   bool       `json:"auto"`            // installs itself at night
	Busy   bool       `json:"busy,omitempty"`  // is being installed right now
	Last   *SelfDone  `json:"last,omitempty"`
}

// SelfDone is how the last change of the program went. The program that did it writes this down for the next one.
type SelfDone struct {
	At   int64     `json:"at"`
	From string    `json:"from"`
	To   string    `json:"to"`
	OK   bool      `json:"ok"`
	Text core.Text `json:"text"`
}

const (
	SelfLast = brand.Etc + "/update-last.json"
	selfAuto = brand.Etc + "/update-self"
	selfUnit = brand.Bin + "-update.service"
)

const autoFile = "/etc/apt/apt.conf.d/52" + brand.Bin

func (e *Engine) updates() {
	add(e, "updates.list", func(ctx context.Context, in struct{ Fresh bool }, _ func(string)) (any, error) {
		if in.Fresh {
			if err := e.aptGet(ctx, nil, "update"); err != nil {
				return nil, err
			}
			e.lookForNews(ctx)
		}
		u, err := waiting(ctx)
		u.Self = e.self(ctx, in.Fresh)
		return u, err
	})
	add(e, "updates.self", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		return nil, e.updateSelf(ctx)
	})
	add(e, "updates.selfauto", func(_ context.Context, in struct{ On bool }, _ func(string)) (any, error) {
		if !in.On {
			return nil, drop(selfAuto)
		}
		_, err := write(selfAuto, "", 0o644)
		return nil, err
	})
	add(e, "updates.install", func(ctx context.Context, in struct{ Safety bool }, log func(string)) (any, error) {
		if err := e.installOwnUpdates(ctx, log); err != nil {
			return nil, err
		}
		if err := e.aptGet(ctx, nil, "update"); err != nil {
			return nil, err
		}
		if !in.Safety {
			// Nothing is taken away: a package whose update would remove another one stays as it is.
			return nil, e.aptGet(ctx, log, "upgrade", "--with-new-pkgs")
		}
		u, err := waiting(ctx)
		if err != nil {
			return nil, err
		}
		args := []string{"install", "--only-upgrade"}
		for _, x := range u.List {
			if x.Safety {
				args = append(args, x.Name)
			}
		}
		if len(args) == 2 {
			log("› " + core.T("nothing waits", "bekleyen yok").EN)
			return nil, nil
		}
		return nil, e.aptGet(ctx, log, args...)
	})
	add(e, "updates.auto", func(ctx context.Context, in struct{ On bool }, log func(string)) (any, error) {
		return nil, e.autoUpdates(ctx, in.On, log)
	})
}

// Listed reads a line of "apt list --upgradable":
// nginx/bookworm-security,now 1.22.1-9+deb12u2 arm64 [upgradable from: 1.22.1-9]
var listed = regexp.MustCompile(`^([a-z0-9][a-z0-9.+-]*)/(\S+) (\S+) \S+ \[[^:\]]+: ([^\]]+)\]`)

func readUpdates(s string) []Update {
	out := []Update{}
	for l := range strings.Lines(s) {
		if m := listed.FindStringSubmatch(l); m != nil {
			out = append(out, Update{Name: m[1], From: m[4], To: m[3], Safety: strings.Contains(m[2], "-security")})
		}
	}
	slices.SortStableFunc(out, func(a, b Update) int {
		if a.Safety != b.Safety {
			if a.Safety {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

func waiting(ctx context.Context) (u Updates, err error) {
	s, err := output(ctx, "env", "LC_ALL=C", "apt", "list", "--upgradable")
	if err != nil {
		return u, err
	}
	u.List = append(ownUpdates(), readUpdates(s)...)
	for _, f := range []string{"/var/lib/apt/periodic/update-success-stamp", "/var/cache/apt/pkgcache.bin"} {
		if st, err := os.Stat(f); err == nil {
			u.Looked = max(u.Looked, st.ModTime().Unix())
		}
	}
	u.Restart = exists("/run/reboot-required") || exists("/var/run/reboot-required")
	u.Auto = nightly(ctx)
	return u, nil
}

// autoUpdates uses the program both systems bring along for this. It only takes packages from their security archives.
func (e *Engine) autoUpdates(ctx context.Context, on bool, log func(string)) error {
	text := "APT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"0\";\n"
	if on {
		if !exists("/usr/bin/unattended-upgrade") {
			if err := e.aptGet(ctx, log, "install", "--no-install-recommends", "unattended-upgrades"); err != nil {
				return err
			}
		}
		text = strings.Replace(text, `"0"`, `"1"`, 1) + "Unattended-Upgrade::Automatic-Reboot \"false\";\nUnattended-Upgrade::Remove-Unused-Kernel-Packages \"true\";\n"
	}
	if _, err := write(autoFile, text, 0o644); err != nil {
		return err
	}
	for _, t := range []string{"apt-daily.timer", "apt-daily-upgrade.timer"} {
		if err := systemctl(ctx, "enable", "--now", t); err != nil && on {
			return err
		}
	}
	return nil
}

// freshLists fetches the package lists when nobody did for a day, so that the page and the letters tell the truth.
func (e *Engine) freshLists(ctx context.Context) {
	for ctx.Err() == nil {
		e.self(ctx, true)
		if u, err := waiting(ctx); err == nil && time.Since(time.Unix(u.Looked, 0)) > 24*time.Hour {
			_ = e.aptGet(ctx, nil, "update")
		}
		select {
		case <-ctx.Done():
		case <-time.After(6 * time.Hour):
		}
	}
}

type knownSelf struct {
	sync.Mutex
	at   time.Time
	self Self
}

// self tells whether there is a newer version of the panel. It asks its makers four times a day, or when somebody wants to know.
func (e *Engine) self(ctx context.Context, fresh bool) Self {
	e.known.Lock()
	defer e.known.Unlock()
	if fresh || e.known.at.IsZero() {
		s := Self{Now: brand.Version}
		src, err := release.From()
		var r release.Release
		if err == nil {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			r, err = src.Look(ctx)
		}
		if err != nil {
			s.Error = &core.AsError(err).Msg
		} else if release.Newer(r.Version, brand.Version) {
			s.New, s.Date, s.Safety, s.Notes = r.Version, r.Date, r.Safety, r.Notes
		}
		e.known.at, e.known.self = time.Now(), s
	}
	s := e.known.self
	s.Auto = exists(selfAuto)
	state, _ := output(ctx, "systemctl", "is-active", selfUnit)
	s.Busy = strings.HasPrefix(state, "activ")
	if raw, err := os.ReadFile(SelfLast); err == nil {
		s.Last = new(SelfDone)
		if json.Unmarshal(raw, s.Last) != nil {
			s.Last = nil
		}
	}
	return s
}

// updateSelf starts the change in a unit of its own, because the engine ends while it runs.
func (e *Engine) updateSelf(ctx context.Context) error {
	s := e.self(ctx, true)
	if s.Error != nil {
		return core.Conflict(*s.Error)
	}
	if s.New == "" {
		return core.Conflict(core.Tf("%s %s is the newest version.", "%s %s en yeni sürüm.", brand.Name, s.Now))
	}
	if s.Busy {
		return core.Conflict(core.T("The new version is being installed already.", "Yeni sürüm zaten kuruluyor."))
	}
	return run(ctx, "systemd-run", "--quiet", "--collect", "--no-block", "--unit="+selfUnit, "--property=Type=oneshot", itself, "update")
}

// ownNights installs new versions at night, a little later on each server, when somebody wants that.
func (e *Engine) ownNights(ctx context.Context) {
	for {
		now := time.Now()
		at := time.Date(now.Year(), now.Month(), now.Day(), 5, rand.IntN(60), rand.IntN(60), 0, now.Location())
		if !at.After(now) {
			at = at.AddDate(0, 0, 1)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(at)):
		}
		// The programs of the customers are updated in the hour before. Starting anew would cut through that.
		for n := 0; n < 24; n++ {
			if said, err := output(ctx, "systemctl", "list-units", "--plain", "--no-legend", appUnits+"*"); err != nil || strings.TrimSpace(said) == "" {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Minute):
			}
		}
		// One that did not work here is not tried again every night.
		s := e.self(ctx, true)
		if !s.Auto || s.New == "" || s.Last != nil && !s.Last.OK && s.Last.To == s.New {
			continue
		}
		if err := e.updateSelf(ctx); err != nil {
			slog.Error("new version not installed", "err", err)
		}
	}
}
