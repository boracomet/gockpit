package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/crate"
)

// The virus scan. ClamAV starts for one account, reads its files as that customer, and ends again: nothing of it stays in
// memory. What it finds can go into a locked folder that belongs to root, from where it comes back when it was a mistake.

const (
	clamscan   = "/usr/bin/clamscan"
	locked     = ".quarantine"
	scanNights = brand.Etc + "/scan-nights"
	scanMemory = 1300 << 20 // the list of known viruses alone fills most of this
	mostFound  = 1000
)

// Finding is a file the scan does not like.
type Finding struct {
	Path string `json:"path"`           // inside the home folder
	Name string `json:"name"`           // of the virus
	File string `json:"file,omitempty"` // where it is locked up
	At   int64  `json:"at,omitempty"`   // since when
	Mode uint32 `json:"mode,omitempty"` // who could read it before
}

// Scan is the last look at the files of an account.
type Scan struct {
	Account string    `json:"account"`
	At      int64     `json:"at"` // 0: never
	Files   int       `json:"files"`
	Seconds int       `json:"seconds"`
	Found   []Finding `json:"found"`
	Locked  []Finding `json:"locked"`
	Fine    []Finding `json:"fine"`   // what somebody said is harmless
	Ready   bool      `json:"ready"`  // the program is there
	Nights  bool      `json:"nights"` // every account, every night
	Busy    bool      `json:"busy"`
}

func (e *Engine) scans() {
	add(e, "scan.get", func(_ context.Context, in Named, _ func(string)) (any, error) {
		if _, err := owned(in.Name); err != nil {
			return nil, err
		}
		s, err := lastScan(in.Name)
		s.Busy = e.scanning.Load()
		return s, err
	})
	add(e, "scan.run", func(ctx context.Context, in Named, log func(string)) (any, error) {
		if _, err := owned(in.Name); err != nil {
			return nil, err
		}
		return nil, e.scan(ctx, in.Name, log)
	})
	add(e, "scan.do", func(_ context.Context, in struct {
		Account, What string
		Paths         []string
	}, _ func(string)) (any, error) {
		return nil, doScan(in.Account, in.What, in.Paths)
	})
	add(e, "scan.nights", func(_ context.Context, in struct{ On bool }, _ func(string)) (any, error) {
		if !in.On {
			return nil, drop(scanNights)
		}
		if !exists(clamscan) {
			return nil, errNoScanner
		}
		_, err := write(scanNights, "", 0o644)
		return nil, err
	})
	// What the panel asks every few minutes, to write to people.
	add(e, "scan.news", func(_ context.Context, _ struct{}, _ func(string)) (any, error) {
		all, err := loadAll[Scan]("scans")
		return slices.DeleteFunc(all, func(s Scan) bool { return len(s.Found) == 0 }), err
	})
}

var errNoScanner = core.Conflict(core.T("The virus scan is not installed. An administrator can add ClamAV under Programs.", "Virüs taraması kurulu değil. Yönetici, Programlar sayfasından ClamAV ekleyebilir."))

func lastScan(account string) (Scan, error) {
	s, err := load[Scan]("scans", account)
	if errors.Is(err, core.ErrNotFound) {
		err = nil
	}
	s.Account, s.Ready, s.Nights = account, exists(clamscan), exists(scanNights)
	return s, err
}

func afterClamAV(e *Engine, ctx context.Context, log func(string)) error {
	// Its own services would stay in memory all day. The list of viruses is fetched before a scan instead.
	for _, u := range []string{"clamav-freshclam.service", "clamav-daemon.service", "clamav-daemon.socket"} {
		_ = systemctl(ctx, "disable", "--now", u)
	}
	return freshViruses(ctx, log)
}

// freshViruses fetches the list of known viruses when it is older than half a day. The program checks its signature.
func freshViruses(ctx context.Context, log func(string)) error {
	newest := time.Time{}
	lists, _ := filepath.Glob("/var/lib/clamav/*.c[lv]d")
	for _, f := range lists {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(newest) {
			newest = st.ModTime()
		}
	}
	if len(lists) > 1 && time.Since(newest) < 12*time.Hour {
		return nil
	}
	log("› " + core.T("the list of known viruses", "bilinen virüslerin listesi").EN)
	err := cmd{name: "freshclam", args: []string{"--stdout", "--no-warnings"}, log: log}.run(ctx)
	if err != nil && len(lists) > 1 && time.Since(newest) < 14*24*time.Hour {
		log("▲ " + err.Error()) // an old list is better than none
		return nil
	}
	return err
}

func (e *Engine) scan(ctx context.Context, account string, log func(string)) error {
	if !exists(clamscan) {
		return errNoScanner
	}
	if !e.scanning.CompareAndSwap(false, true) {
		return core.Conflict(core.T("Another scan is running. Try again when it is done.", "Başka bir tarama sürüyor. Bitince yeniden deneyin."))
	}
	defer e.scanning.Store(false)
	if m := memInfo()["MemAvailable"]; m > 0 && m < scanMemory {
		return core.Conflict(core.Tf("The scan needs about %d MB of free memory, and this server has %d MB.", "Tarama için yaklaşık %d MB boş bellek gerekir, bu sunucuda %d MB var.", scanMemory>>20, m>>20))
	}
	if err := freshViruses(ctx, log); err != nil {
		return err
	}
	old, err := lastScan(account)
	if err != nil {
		return err
	}
	start := time.Now()
	h := home(account)
	r := scanReader{home: h + "/"}
	log("› " + h)
	err = cmd{name: "systemd-run", args: []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--uid=" + account, "--gid=" + account, "--slice=" + brand.Bin + "-scan.slice", "--working-directory=/",
		"-p", "Nice=19", "-p", "IOSchedulingClass=idle", "-p", "CPUWeight=10", "-p", "IOWeight=10", "-p", "MemoryMax=3G", "-p", "TasksMax=16", "-p", "RuntimeMaxSec=4h",
		"-p", "NoNewPrivileges=yes", "-p", "ProtectSystem=strict", "-p", "ProtectHome=read-only", "-p", "PrivateTmp=yes", "-p", "PrivateDevices=yes", "-p", "PrivateNetwork=yes", "-p", "CapabilityBoundingSet=", "-p", "RestrictAddressFamilies=AF_UNIX",
		clamscan, "--recursive", "--infected", "--stdout", "--follow-dir-symlinks=0", "--follow-file-symlinks=0", "--cross-fs=no", "--max-filesize=50M", "--max-scansize=200M", "--exclude-dir=^" + regexp.QuoteMeta(h+"/"+locked), "--exclude-dir=^" + regexp.QuoteMeta(h) + "/sites/[^/]*/" + regexp.QuoteMeta(crate.Store), h},
		log: r.line}.run(ctx)
	var te *toolError
	if err != nil && (!r.whole || !errors.As(err, &te)) { // it ends with 1 when it found something and with 2 when it could not read a file
		return err
	}
	s := old
	s.At, s.Files, s.Seconds = time.Now().Unix(), r.files, int(time.Since(start).Seconds())
	s.Found = append([]Finding{}, slices.DeleteFunc(r.found, func(f Finding) bool { return slices.Contains(old.Fine, f) })...)
	for _, f := range s.Found {
		log("▲ " + f.Path + ": " + f.Name)
	}
	log(core.Tf("%d files, %d findings", "%d dosya, %d bulgu", r.files, len(s.Found)).EN)
	return save("scans", account, s)
}

var scanLine = regexp.MustCompile(`^(.+): (\S{1,200}) FOUND$`)

// scanReader reads what the program writes, line by line. whole says that it came to its end. A file can have a name that
// looks like a line of its own; all it can do is to accuse another file of the same customer.
type scanReader struct {
	home  string
	found []Finding
	files int
	whole bool
}

func (r *scanReader) line(l string) {
	if v, ok := strings.CutPrefix(l, "Scanned files: "); ok {
		r.files, _ = strconv.Atoi(v)
		r.whole = true
		return
	}
	m := scanLine.FindStringSubmatch(l)
	if m == nil || len(r.found) >= mostFound {
		return
	}
	p, ok := strings.CutPrefix(m[1], r.home)
	if ok && filepath.IsLocal(p) && filepath.Clean(p) == p && !slices.ContainsFunc(r.found, func(f Finding) bool { return f.Path == p }) {
		r.found = append(r.found, Finding{Path: p, Name: m[2]})
	}
}

// doScan does something about findings: lock them up, take them back, delete them, or believe that they are harmless.
func doScan(account, what string, paths []string) error {
	b, err := openBox(account)
	if err != nil {
		return err
	}
	defer b.Close()
	s, err := lastScan(account)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return core.Bad("paths", core.T("Choose at least one file.", "En az bir dosya seçin."))
	}
	at := func(l []Finding, p string) int {
		return slices.IndexFunc(l, func(f Finding) bool { return f.Path == p })
	}
	for _, p := range paths {
		i, j := at(s.Found, p), at(s.Locked, p)
		switch what {
		case "lock":
			if i < 0 {
				return core.ErrNotFound
			}
			f := s.Found[i]
			if gone, err := b.lock(&f); err != nil {
				return err
			} else if !gone {
				s.Locked = append(s.Locked, f)
			}
			s.Found = slices.Delete(s.Found, i, i+1)
		case "back":
			if j < 0 {
				return core.ErrNotFound
			}
			if err := b.unlock(s.Locked[j]); err != nil {
				return err
			}
			s.Fine = append(s.Fine, Finding{Path: p, Name: s.Locked[j].Name})
			s.Locked = slices.Delete(s.Locked, j, j+1)
		case "fine":
			if i < 0 {
				return core.ErrNotFound
			}
			s.Fine = append(s.Fine, s.Found[i])
			s.Found = slices.Delete(s.Found, i, i+1)
		case "remove":
			if j < 0 {
				return core.ErrNotFound
			}
			if err := b.Remove(locked + "/" + s.Locked[j].File); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			s.Locked = slices.Delete(s.Locked, j, j+1)
		default:
			return core.ErrNotFound
		}
		// Written after each one, so that a file never lies in the locked folder without a name.
		if len(s.Fine) > mostFound {
			s.Fine = s.Fine[len(s.Fine)-mostFound:]
		}
		if err := save("scans", account, s); err != nil {
			return err
		}
	}
	return nil
}

// lockedBy is root. Tests are not.
var lockedBy = 0

// lock puts a file into the locked folder. gone says that it is not there any more, which is as good.
func (b *box) lock(f *Finding) (gone bool, err error) {
	st, err := b.Lstat(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() {
		return false, core.Conflict(core.Tf("%s is no plain file any more. Scan again.", "%s artık düz bir dosya değil. Yeniden tarayın.", f.Path))
	}
	if err := b.Mkdir(locked, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return false, err
	}
	// The home belongs to the customer, who may have put something else in this place.
	if st, err := b.Lstat(locked); err != nil || !st.IsDir() {
		return false, core.Conflict(core.Tf("There is something else at %s. Move it away first.", "%s adında başka bir şey var. Önce onu kaldırın.", locked))
	}
	if err := errors.Join(b.Lchown(locked, lockedBy, lockedBy), b.Chmod(locked, 0o700)); err != nil {
		return false, err
	}
	f.File, f.At, f.Mode = rand.Text(), time.Now().Unix(), uint32(st.Mode().Perm())
	if err := b.Rename(f.Path, locked+"/"+f.File); err != nil {
		return false, err
	}
	return false, errors.Join(b.Lchown(locked+"/"+f.File, lockedBy, lockedBy), b.Chmod(locked+"/"+f.File, 0o600))
}

// unlock brings a file back to where it was, unless there is a new one.
func (b *box) unlock(f Finding) error {
	from := locked + "/" + f.File
	if st, err := b.Lstat(from); err != nil || !st.Mode().IsRegular() {
		return core.ErrNotFound
	}
	if _, err := b.Lstat(f.Path); err == nil {
		return core.Conflict(core.Tf("There is a new file at %s. Move it away first.", "%s konumunda yeni bir dosya var. Önce onu taşıyın.", f.Path))
	}
	if err := b.mkdirs(filepath.Dir(f.Path)); err != nil {
		return err
	}
	mode := os.FileMode(f.Mode).Perm()
	if mode == 0 { // locked up before this was kept
		mode = 0o644
	}
	return errors.Join(b.Lchown(from, b.uid, b.gid), b.Chmod(from, mode), b.Rename(from, f.Path))
}

// scanEvery looks at all accounts at night, one after the other.
func (e *Engine) scanEvery(ctx context.Context) {
	for {
		t := time.Now()
		at := time.Date(t.Year(), t.Month(), t.Day(), 2, 15+mrand.IntN(45), 0, 0, t.Location())
		if !at.After(t) {
			at = at.AddDate(0, 0, 1)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(at)):
		}
		if !exists(scanNights) {
			continue
		}
		accounts, err := loadAll[core.Account]("accounts")
		if err != nil {
			slog.Error("scan", "err", err)
		}
		for _, a := range accounts {
			if err := e.scan(ctx, a.Name, func(string) {}); err != nil {
				slog.Error("scan", "account", a.Name, "err", err)
			}
		}
	}
}
