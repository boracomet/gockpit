package engine

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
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
}

const autoFile = "/etc/apt/apt.conf.d/52" + brand.Bin

func (e *Engine) updates() {
	add(e, "updates.list", func(ctx context.Context, in struct{ Fresh bool }, _ func(string)) (any, error) {
		if in.Fresh {
			if err := e.aptGet(ctx, nil, "update"); err != nil {
				return nil, err
			}
			e.lookForNews(ctx)
		}
		return waiting(ctx)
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
	b, _ := os.ReadFile(autoFile)
	u.Auto = strings.Contains(string(b), `Unattended-Upgrade "1"`)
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
		if u, err := waiting(ctx); err == nil && time.Since(time.Unix(u.Looked, 0)) > 24*time.Hour {
			_ = e.aptGet(ctx, nil, "update")
		}
		select {
		case <-ctx.Done():
		case <-time.After(6 * time.Hour):
		}
	}
}
