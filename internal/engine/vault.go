package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
)

// A backup of an account has three folders: /home is its home folder, /mail holds a folder for every mail domain, and
// /meta what else is needed to bring it back:
//
//	account.json   what the panel knows
//	secrets.json   hashes of the passwords of the system and the databases
//	databases/     one dump for each
//	sites/ID/      certificate and deploy key
//	dkim/ dnssec/  the keys that sign mail and DNS
//
// and what belongs to mail beside the letters: see notes.go.

type secrets struct {
	Shadow string            `json:"shadow,omitempty"`
	DB     map[string]string `json:"db"` // "mariadb ali_wp": the hash
}

var workDir = brand.Backups + "/work"

// workplace makes an empty folder only root can enter.
func workplace() (dir string, done func(), err error) {
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", nil, err
	}
	dir, err = os.MkdirTemp(workDir, "")
	return dir, func() { _ = os.RemoveAll(dir) }, err
}

// sweepWork takes away what a stopped engine left behind.
func sweepWork(ctx context.Context) {
	_ = systemctl(ctx, "stop", brand.Bin+"-vault-*.service")
	_ = os.RemoveAll(workDir)
	_ = os.RemoveAll(brand.Run + "/vault")
}

type saveArgs struct {
	Repo
	Parcel core.Parcel
	Tags   []string
	Home   []string // parts of the home folder; empty means all of it
	Leave  []string // parts of the home folder that stay out
	Count  string   // backups with this tag are counted …
	Keep   int      // … and only so many stay
}

var reTag = regexp.MustCompile(`^[a-z0-9-]{1,60}$`)

func (e *Engine) vault() {
	add(e, "vault.save", func(ctx context.Context, in saveArgs, log func(string)) (any, error) {
		return saveAccount(ctx, in, log)
	})
	add(e, "vault.list", func(ctx context.Context, in Repo, _ func(string)) (any, error) { return in.list(ctx) })
	add(e, "vault.forget", func(ctx context.Context, in struct {
		Repo
		IDs []string
	}, _ func(string)) (any, error) {
		defer in.alone()()
		return nil, in.forget(ctx, in.IDs)
	})
	add(e, "vault.erase", func(ctx context.Context, in Repo, _ func(string)) (any, error) {
		defer in.alone()()
		return nil, in.erase(ctx)
	})
	add(e, "vault.test", func(ctx context.Context, in Repo, _ func(string)) (any, error) { return testPlace(ctx, in) })
	add(e, "vault.look", func(ctx context.Context, in struct {
		Source
		Path string
	}, _ func(string)) (any, error) {
		all, _, err := in.look(ctx, in.Snap, in.Path)
		return all, err
	})
	add(e, "vault.parcel", func(ctx context.Context, in Source, _ func(string)) (any, error) { return in.parcel(ctx) })
	add(e, "vault.need", func(ctx context.Context, in struct{ Names []string }, log func(string)) (any, error) {
		for _, n := range in.Names {
			if i := slices.IndexFunc(packets, func(p packet) bool { return p.name == n }); i >= 0 && !exists(packets[i].program) {
				log("› " + packets[i].title)
				if err := e.install(ctx, n, log); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	})
	add(e, "vault.meta", func(ctx context.Context, in metaArgs, log func(string)) (any, error) {
		return nil, restoreMeta(ctx, in)
	})
	add(e, "vault.files", func(ctx context.Context, in filesArgs, log func(string)) (any, error) {
		if len(in.Clean) == 0 { // single files are noticed like every other change
			return nil, restoreFiles(ctx, in, log)
		}
		// The smaller copies of pictures are made anew from what comes back. None is made while that happens.
		small, err := smallPictures(in.Account)
		if err != nil {
			return nil, err
		}
		for _, s := range small {
			if slices.Contains(in.Clean, "sites/"+s.Dir) {
				defer e.albums.watch(&s)
				if err := e.dropPictures(ctx, &s); err != nil {
					return nil, err
				}
			}
		}
		return nil, restoreFiles(ctx, in, log)
	})
	add(e, "vault.database", func(ctx context.Context, in dbArgs, log func(string)) (any, error) {
		return nil, restoreDB(ctx, in)
	})
	add(e, "vault.mail", func(ctx context.Context, in mailArgs, log func(string)) (any, error) {
		return nil, restoreMail(ctx, in)
	})
	add(e, "vault.notes", func(ctx context.Context, in notesArgs, log func(string)) (any, error) {
		return nil, e.restoreNotes(ctx, in, log)
	})
	add(e, "vault.open", func(ctx context.Context, in pass, _ func(string)) (any, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		in.until = time.Now().Add(time.Minute)
		word := core.Secret(20)
		tickets.Range(func(k, v any) bool {
			if time.Now().After(v.(pass).until) {
				tickets.Delete(k)
			}
			return true
		})
		tickets.Store(word, in)
		return word, nil
	})
}

// saveAccount makes one backup of an account at one place.
func saveAccount(ctx context.Context, in saveArgs, log func(string)) (any, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	a := in.Parcel.Account
	if _, err := owned(a); err != nil {
		return nil, err
	}
	for _, t := range append(slices.Clone(in.Tags), in.Count) {
		if t != "" && !reTag.MatchString(t) {
			return nil, core.ErrDenied
		}
	}
	defer in.alone()()
	if in.Place.Kind != "local" {
		if err := in.knock(ctx); err != nil {
			return nil, err
		}
	}
	work, done, err := workplace()
	if err != nil {
		return nil, err
	}
	defer done()
	if err := pack(ctx, work+"/meta", &in.Parcel, log); err != nil {
		return nil, err
	}
	see := []string{home(a) + ":/home", work + "/meta:/meta", work + "/mail:/mail"}
	if err := os.Mkdir(work+"/mail", 0o755); err != nil {
		return nil, err
	}
	for _, m := range in.Parcel.Mail {
		if exists(vmail + "/" + m.Domain) {
			if err := os.Mkdir(work+"/mail/"+m.Domain, 0o755); err != nil {
				return nil, err
			}
			see = append(see, vmail+"/"+m.Domain+":/mail/"+m.Domain)
		}
	}
	args := []string{"backup", "--host", a, "--exclude", "/home/" + locked, "--exclude", "/home/.cache", "--exclude", "/home/.npm", "--exclude", "/home/sites/*/.home/.cache", "--exclude", "/home/sites/*/.home/.npm"}
	for _, t := range in.Tags {
		args = append(args, "--tag", t)
	}
	posts, _, err := signposts(a)
	if err != nil {
		return nil, err
	}
	for _, d := range posts {
		args = append(args, "--exclude", "/home/sites/"+d)
	}
	small, err := smallPictures(a)
	if err != nil {
		return nil, err
	}
	for _, s := range small { // they can be made again at any time
		args = append(args, "--exclude", "/home/sites/"+s.Dir+"/"+pictures.Folder)
	}
	for _, p := range in.Leave {
		if p, err = core.PlainPath("path", p); err != nil {
			return nil, err
		}
		args = append(args, "--exclude", "/home/"+p)
	}
	for _, p := range in.Home {
		if p, err = core.PlainPath("path", p); err != nil {
			return nil, err
		}
		args = append(args, "/home/"+p)
	}
	if len(in.Home) == 0 {
		args = append(args, "/home")
	}
	var s struct {
		Type  string  `json:"message_type"`
		Done  float64 `json:"percent_done"`
		ID    string  `json:"snapshot_id"`
		Total int64   `json:"total_bytes_processed"`
		Added int64   `json:"data_added_packed"`
	}
	next := 0.2
	out := &tail{log: func(l string) {
		if json.Unmarshal([]byte(l), &s) == nil && s.Type == "status" && s.Done >= next {
			log(fmt.Sprintf("  %.0f %%", s.Done*100))
			next = s.Done + 0.2
		}
	}}
	goOn := still(ctx, a, log)
	err = in.do(ctx, true, job{see: see, out: out}, append(args, "/meta", "/mail")...)
	goOn()
	out.end()
	// 3: some files were gone or unreadable at that moment. The others are there.
	if err != nil && (exitCode(err) != resticPartly || s.ID == "") {
		return nil, err
	}
	if in.Keep > 0 && in.Count != "" {
		if err := in.thin(ctx, in.Count, in.Keep); err != nil {
			return nil, err
		}
	}
	return Snap{ID: s.ID, At: time.Now().Unix(), Tags: in.Tags, Size: s.Total, Added: s.Added}, nil
}

// pack writes the folder /meta of a backup.
func pack(ctx context.Context, dir string, p *core.Parcel, log func(string)) error {
	for _, d := range []string{"", "/databases", "/sites", "/dkim", "/dnssec"} {
		if err := os.Mkdir(dir+d, 0o700); err != nil {
			return err
		}
	}
	put := func(name string, v any) error {
		raw, err := json.MarshalIndent(v, "", "  ")
		if err == nil {
			err = os.WriteFile(dir+"/"+name, raw, 0o600)
		}
		return err
	}
	if err := put("account.json", p); err != nil {
		return err
	}
	s := secrets{DB: map[string]string{}}
	if l, err := output(ctx, "getent", "shadow", p.Account); err == nil {
		if f := strings.Split(l, ":"); len(f) > 1 {
			s.Shadow = f[1]
		}
	}
	var room int64
	sizes := dbSizes(ctx)
	for _, d := range p.Databases {
		room += sizes[d.Engine+"/"+d.Name]
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err == nil && room > int64(fs.Bavail)*int64(fs.Bsize) {
		return core.Conflict(core.T("There is not enough room on this server to write the databases down first.", "Veritabanlarını önce bir kenara yazmak için bu sunucuda yeterli yer yok."))
	}
	for _, d := range p.Databases {
		db := Database{Engine: d.Engine, Account: p.Account, Name: d.Name, User: d.User}
		if err := db.check(); err != nil {
			return err
		}
		log("› " + d.Name)
		if err := func() error {
			f, err := os.OpenFile(dir+"/databases/"+d.File(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			return errors.Join(kindOf(d.Engine).dump(ctx, db, f), f.Close()) // not compressed: restic finds what is new in it only then
		}(); err != nil {
			return err
		}
		keep := func(user string) {
			if s.DB[d.Engine+" "+user] = kindOf(d.Engine).stored(ctx, db); s.DB[d.Engine+" "+user] == "" {
				log("▲ The password of " + user + " could not be read. After a restore it needs a new one.")
			}
		}
		if d.User != "" {
			keep(d.User)
		}
		for _, x := range d.Users {
			db.User = x.Name
			if err := db.check(); err != nil {
				return err
			}
			keep(x.Name)
		}
	}
	if err := put("secrets.json", s); err != nil {
		return err
	}
	for _, x := range p.Sites {
		if o, err := siteByID(x.ID); err != nil || o.Account != p.Account {
			return core.ErrNotFound
		}
		to := dir + "/sites/" + siteName(x.ID)
		if err := os.Mkdir(to, 0o700); err != nil {
			return err
		}
		for _, f := range []string{certDir(x.ID) + "/key.pem", certDir(x.ID) + "/full.pem", siteEtc(x.ID) + keyFile, siteEtc(x.ID) + keyFile + ".pub"} {
			if err := copyPlain(f, to+"/"+filepath.Base(f)); err != nil {
				return err
			}
		}
	}
	if err := packCrates(ctx, dir, p); err != nil {
		return err
	}
	for _, m := range p.Mail {
		name, err := core.Domain("domain", m.Domain)
		if err != nil || name != m.Domain {
			return core.ErrDenied
		}
		for _, ext := range []string{".key", ".txt"} {
			if err := copyPlain(dkimDir+"/"+name+ext, dir+"/dkim/"+name+ext); err != nil {
				return err
			}
		}
	}
	if err := packNotes(ctx, dir, p, log); err != nil {
		return err
	}
	for _, z := range p.Zones {
		name, err := core.Domain("domain", z.Name)
		if err != nil || name != z.Name {
			return core.ErrDenied
		}
		keys, _ := filepath.Glob(bindKeys + "/K" + name + ".+*")
		for _, k := range keys {
			if err := copyPlain(k, dir+"/dnssec/"+filepath.Base(k)); err != nil {
				return err
			}
		}
	}
	return nil
}

const bindKeys = "/var/cache/bind"

// copyPlain copies a small file of the system. One that is not there is no problem.
func copyPlain(from, to string) error {
	raw, err := os.ReadFile(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(to, raw, 0o600)
}

var reShadow = regexp.MustCompile(`^\$[0-9a-z]{1,3}\$[A-Za-z0-9./$,=_-]{10,300}$`)

// Restoring

// Source is where a restore takes its data from: a backup, or what an import has unpacked on this server.
type Source struct {
	Repo
	Snap  string `json:"snap,omitempty"`
	Stage string `json:"stage,omitempty"`
}

var (
	reStage  = regexp.MustCompile(`^[a-z0-9]{10,60}$`)
	stageDir = brand.Backups + "/import"
)

func (s *Source) check() error {
	if s.Stage != "" {
		if !reStage.MatchString(s.Stage) || !exists(stageDir+"/"+s.Stage+"/files") {
			return core.ErrNotFound
		}
		return nil
	}
	if !reSnap.MatchString(s.Snap) {
		return core.ErrNotFound
	}
	return s.Repo.check()
}

func (s *Source) stage() (*os.Root, error) { return os.OpenRoot(stageDir + "/" + s.Stage + "/files") }

// tar writes a folder as an archive, with the content of the folder at its top.
func (s *Source) tar(ctx context.Context, at string, w io.Writer) error {
	at = path.Clean("/" + at)
	if s.Stage != "" {
		root, err := s.stage()
		if err != nil {
			return err
		}
		defer root.Close()
		return tarRoot(root, at, w)
	}
	return s.do(ctx, false, job{out: w}, "dump", "--no-lock", s.Snap+":"+at, "/")
}

// file writes one file.
func (s *Source) file(ctx context.Context, at string, w io.Writer) error {
	at = path.Clean("/" + at)
	if s.Stage != "" {
		root, err := s.stage()
		if err != nil {
			return err
		}
		defer root.Close()
		f, err := root.Open(at[1:])
		if err != nil {
			return core.ErrNotFound.With(err)
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	}
	return s.do(ctx, false, job{out: w}, "dump", "--no-lock", s.Snap, at)
}

// meta brings parts of /meta into a folder of root.
func (s *Source) meta(ctx context.Context, only ...string) (dir string, done func(), err error) {
	if s.Stage != "" {
		return stageDir + "/" + s.Stage + "/files/meta", func() {}, nil
	}
	dir, done, err = workplace()
	if err != nil {
		return "", nil, err
	}
	args := []string{"restore", "--no-lock", s.Snap + ":/meta", "--target", "/to"}
	for _, o := range only {
		args = append(args, "--include", "/"+o)
	}
	if err := s.do(ctx, false, job{change: []string{dir + ":/to"}, out: io.Discard}, args...); err != nil {
		done()
		return "", nil, err
	}
	return dir, done, nil
}

func (s *Source) parcel(ctx context.Context) (p core.Parcel, err error) {
	if err := s.check(); err != nil {
		return p, err
	}
	var b bytes.Buffer
	if err := s.file(ctx, "/meta/account.json", &b); err != nil {
		return p, err
	}
	if err := json.Unmarshal(b.Bytes(), &p); err != nil {
		return p, err
	}
	if p.Format > core.ParcelFormat {
		return p, core.Conflict(core.T("This backup was made by a newer version. Update this panel first.", "Bu yedeği daha yeni bir sürüm yapmış. Önce bu paneli güncelleyin."))
	}
	return p, nil
}

type metaArgs struct {
	Source
	Account string
	Shadow  bool             // the password for SSH and SFTP
	Sites   map[string]int64 // the number of a site in the backup and here
	Images  map[string]int64 // sites of which only the version of the image comes back, because their settings stay
	Mail    []string         // domains
	Zones   []string
	Doors   map[string]int64 // mail domains with their number here, whose certificates come too
}

// restoreMeta puts keys and certificates in place. It runs before the sites, mail and DNS are told about them.
func restoreMeta(ctx context.Context, in metaArgs) error {
	if err := in.check(); err != nil {
		return err
	}
	if _, err := owned(in.Account); err != nil {
		return err
	}
	dir, done, err := in.meta(ctx, "secrets.json", "sites", "dkim", "dnssec", "doors")
	if err != nil {
		return err
	}
	defer done()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if raw, err := root.ReadFile("secrets.json"); err == nil && in.Shadow {
		var s secrets
		if json.Unmarshal(raw, &s) == nil && reShadow.MatchString(s.Shadow) {
			if err := run(ctx, "usermod", "--password", s.Shadow, in.Account); err != nil {
				return err
			}
		}
	}
	for old, id := range in.Images {
		if s, err := siteByID(id); err != nil || s.Account != in.Account {
			return core.ErrDenied
		}
		if n, err := strconv.ParseInt(old, 10, 64); err != nil || n < 1 {
			return core.ErrNotFound
		}
		if err := restoreImage(root, old, id, true); err != nil {
			return err
		}
	}
	for old, id := range in.Sites {
		if n, err := strconv.ParseInt(old, 10, 64); err != nil || n < 1 || id < 1 {
			return core.ErrNotFound
		}
		if s, err := siteByID(id); err == nil && s.Account != in.Account {
			return core.ErrDenied
		}
		if err := restoreImage(root, old, id, false); err != nil {
			return err
		}
		key, err1 := root.ReadFile("sites/" + old + "/key.pem")
		cert, err2 := root.ReadFile("sites/" + old + "/full.pem")
		if err1 == nil && err2 == nil && pair(string(cert), string(key)) == nil {
			if _, err := write(certDir(id)+"/key.pem", string(key), 0o600); err != nil {
				return err
			}
			if _, err := write(certDir(id)+"/full.pem", string(cert), 0o644); err != nil {
				return err
			}
		}
		if key, err := root.ReadFile("sites/" + old + keyFile); err == nil {
			if err := os.MkdirAll(siteEtc(id), 0o755); err != nil {
				return err
			}
			if _, err := write(siteEtc(id)+keyFile, string(key), 0o600); err != nil {
				return err
			}
			if pub, err := root.ReadFile("sites/" + old + keyFile + ".pub"); err == nil {
				if _, err := write(siteEtc(id)+keyFile+".pub", string(pub), 0o644); err != nil {
					return err
				}
			}
		}
	}
	if err := restoreDoors(root, in.Doors); err != nil {
		return err
	}
	for _, d := range in.Mail {
		if name, err := core.Domain("domain", d); err != nil || name != d {
			return core.ErrDenied
		}
		key, err1 := root.ReadFile("dkim/" + d + ".key")
		txt, err2 := root.ReadFile("dkim/" + d + ".txt")
		if err1 != nil || err2 != nil || !exists(dkimDir) {
			continue
		}
		if _, err := write(dkimDir+"/"+d+".key", string(key), 0o600); err != nil {
			return err
		}
		if _, err := write(dkimDir+"/"+d+".txt", string(txt), 0o644); err != nil {
			return err
		}
		if err := run(ctx, "chown", "_rspamd:_rspamd", dkimDir+"/"+d+".key"); err != nil {
			return err
		}
	}
	for _, z := range in.Zones {
		if name, err := core.Domain("domain", z); err != nil || name != z {
			return core.ErrDenied
		}
		// Keys that are here already are in use. Two sets would make the answers wrong.
		if have, _ := filepath.Glob(bindKeys + "/K" + z + ".+*"); len(have) > 0 || !exists(bindKeys) {
			continue
		}
		names, _ := filepath.Glob(dir + "/dnssec/K" + z + ".+*")
		for _, n := range names {
			n = filepath.Base(n)
			raw, err := root.ReadFile("dnssec/" + n)
			if err != nil {
				return err
			}
			if _, err := write(bindKeys+"/"+n, string(raw), 0o600); err != nil {
				return err
			}
			if err := run(ctx, "chown", "bind:bind", bindKeys+"/"+n); err != nil {
				return err
			}
		}
	}
	return nil
}

type filesArgs struct {
	Source
	Account string
	From    string   // below the home folder in the backup
	To      string   // below the home folder here
	Clean   []string // folders that are emptied first
}

// smallPictures are the sites of an account that keep smaller copies of their pictures.
func smallPictures(account string) ([]core.Site, error) {
	all, err := loadAll[core.Site]("sites")
	return slices.DeleteFunc(all, func(s core.Site) bool { return s.Account != account || !s.Pictures }), err
}

// within runs a line of our own as somebody else, who sees only one folder of all homes and mailboxes.
func within(ctx context.Context, name, dir, line string, args []string, in io.Reader) error {
	run := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--uid=" + name, "--gid=" + name, "--working-directory=" + dir}
	if name != "vmail" {
		run = append(run, "--slice="+slice(name))
	}
	for _, x := range append([]string{"UMask=0022", "ProtectHome=tmpfs", "BindPaths=" + dir, "ProtectSystem=strict", "ReadWritePaths=" + dir, "RuntimeMaxSec=86400", "CapabilityBoundingSet=", "ProtectProc=invisible",
		"InaccessiblePaths=-" + brand.Etc + " -" + brand.Backups + " -/var/lib/mysql -/var/lib/postgresql"}, lockedDown...) {
		run = append(run, "-p", x)
	}
	run = append(run, "/bin/sh", "-c")
	for _, a := range append([]string{line, "sh"}, args...) {
		run = append(run, strings.ReplaceAll(a, "$", "$$")) // systemd would fill in ${…} itself
	}
	err := cmd{name: "systemd-run", args: run, in: in}.run(ctx)
	var te *toolError
	if errors.As(err, &te) {
		if strings.Contains(te.said, "quota") || strings.Contains(te.said, "No space left") {
			return core.Conflict(core.T("There is not enough disk space for these files.", "Bu dosyalar için disk alanı yetmiyor.")).With(err)
		}
		first, _, _ := strings.Cut(te.said, "\n")
		return &core.Error{Status: 500, Code: "files", Msg: core.Tf("The files could not be written: %s", "Dosyalar yazılamadı: %s", first)}
	}
	return err
}

// unpack is the last part of every restore of files: the owner unpacks them, so they can only land where the owner may
// write. What the archive says about owners does not count.
const unpack = `exec tar -xpf - --no-same-owner --warning=no-timestamp `

func restoreFiles(ctx context.Context, in filesArgs, log func(string)) error {
	if err := in.check(); err != nil {
		return err
	}
	a, err := owned(in.Account)
	if err != nil {
		return err
	}
	from, err := core.Rel("path", in.From)
	if err != nil {
		return err
	}
	to, err := core.Rel("path", in.To)
	if err != nil {
		return err
	}
	// Without a command line only the folder "sites" belongs to the customer.
	if !a.Shell && to != "sites" && !strings.HasPrefix(to, "sites/") {
		if from != "." || to != "." {
			return core.Bad("path", core.T("These files lie outside the folder of the sites.", "Bu dosyalar sitelerin klasörünün dışında."))
		}
		if in.Stage == "" {
			if err := in.beside(ctx, a.Name, false); err != nil {
				return err
			}
		}
		from, to = "sites", "sites"
	}
	dir := true
	if in.Stage == "" && from != "." {
		one := []Entry(nil)
		if one, dir, err = in.look(ctx, in.Snap, "/home/"+from); err != nil {
			return err
		}
		if !dir && len(one) == 0 {
			return core.ErrNotFound
		}
	}
	log("› " + to)
	if s, rel, ok := crateAt(in.Account, to); ok && len(in.Clean) == 0 { // a part of it, while the container goes on
		return in.intoCrate(ctx, &s, from, rel, dir)
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	if !dir {
		go func() { pw.CloseWithError(in.file(ctx, "/home/"+from, pw)) }()
		return within(ctx, in.Account, home(in.Account), `mkdir -p -- "$1" && cd -- "$1" && rm -rf -- "$2" && cat > "$2"`, []string{path.Dir(to), path.Base(to)}, pr)
	}
	args := []string{to}
	for _, c := range in.Clean {
		if c, err = core.PlainPath("path", c); err != nil {
			return err
		}
		if c != "." && (a.Shell || strings.HasPrefix(c, "sites/")) {
			args = append(args, c)
		}
	}
	const line = `to=$1; shift; for d; do [ ! -d "$d" ] || (cd -- "$d" && find . -mindepth 1 -maxdepth 1 ! -name .home -exec rm -rf -- {} +) || exit; done; mkdir -p -- "$to" && cd -- "$to" && `
	crates, err := cratesOf(in.Account, func(d string) bool { return to == "." || to == "sites" || to == "sites/"+d })
	if err != nil {
		return err
	}
	return aroundCrates(ctx, &in.Source, crates, func(d string) string {
		if to == "sites/"+d {
			return from
		}
		return path.Join(from, strings.TrimPrefix("sites/"+d, to+"/"))
	}, func() error {
		go func() { pw.CloseWithError(in.tar(ctx, "/home/"+from, pw)) }()
		return within(ctx, in.Account, home(in.Account), line+unpack+"--no-overwrite-dir", args, pr)
	})
}

// beside brings back what lies next to "sites" in the home folder of a customer without a command line. That folder
// belongs to root, so the engine makes the names and the customer fills them.
func (s *Source) beside(ctx context.Context, account string, clean bool) error {
	all, _, err := s.look(ctx, s.Snap, "/home")
	if err != nil {
		return err
	}
	b, err := openBox(account)
	if err != nil {
		return err
	}
	defer b.Close()
	if clean {
		now, err := fs.ReadDir(b.FS(), ".")
		if err != nil {
			return err
		}
		for _, x := range now {
			if x.Name() != "sites" && x.Name() != locked {
				if err := b.RemoveAll(x.Name()); err != nil {
					return err
				}
			}
		}
	}
	for _, x := range all {
		if x.Name == "sites" || x.Name == locked || x.Link {
			continue
		}
		line, read := `cat > "$1"`, s.file
		if x.Dir {
			line, read = `cd -- "$1" && `+unpack+"--no-overwrite-dir", s.tar
			err = b.mkdirs(x.Name)
		} else {
			var f *os.File
			if f, err = b.create(x.Name); err == nil {
				err = f.Close()
			}
		}
		if err != nil {
			return readable(err)
		}
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(read(ctx, "/home/"+x.Name, pw)) }()
		err = within(ctx, account, home(account), line, []string{x.Name}, pr)
		_ = pr.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

type dbArgs struct {
	Source
	From     string // the name of the dump
	To       Database
	FromUser string // whose password it had
	Hash     string // of an import, when it is known
	Users    []core.DBUser
	Only     bool // nobody else may reach the database: others came with an earlier round of a move
}

func restoreDB(ctx context.Context, in dbArgs) error {
	if err := errors.Join(in.check(), in.To.check()); err != nil {
		return err
	}
	if in.To.Name == "" || in.To.User == "" || filepath.Base(in.From) != in.From {
		return core.ErrNotFound
	}
	k := kindOf(in.To.Engine)
	if !k.there() {
		return core.Conflict(core.Tf("%s is not installed on this server.", "Bu sunucuda %s kurulu değil.", k.name()))
	}
	// The dump comes here whole first, so that a line that breaks does not leave half a database.
	dir, done, err := in.meta(ctx, "secrets.json", "databases/"+in.From)
	if err != nil {
		return err
	}
	defer done()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open("databases/" + in.From)
	if err != nil {
		return core.ErrNotFound.With(err)
	}
	defer f.Close()
	hash, s := in.Hash, secrets{}
	if raw, err := root.ReadFile("secrets.json"); err == nil && json.Unmarshal(raw, &s) == nil && hash == "" {
		hash = s.DB[in.To.Engine+" "+in.FromUser]
	}
	if !k.good(hash) {
		hash = ""
	}
	if err := k.revive(ctx, in.To, hash); err != nil {
		return err
	}
	for _, x := range in.Users { // before the content: what it brings is theirs to read then
		a := extraArgs{Database: in.To, Read: x.Read}
		a.User, a.Password = x.Name, ""
		if x.Name == in.To.User {
			return core.ErrDenied
		}
		if err := extraDB(ctx, a, s.DB[in.To.Engine+" "+x.Name]); err != nil {
			return err
		}
	}
	if in.Only {
		now, err := k.extras(ctx, in.To)
		if err != nil {
			return err
		}
		for _, n := range now {
			if n != in.To.User && !slices.ContainsFunc(in.Users, func(x core.DBUser) bool { return x.Name == n }) {
				old := in.To
				old.User = n
				if err := k.dropExtra(ctx, old); err != nil {
					return err
				}
			}
		}
	}
	r, err := unzipped(f)
	if err != nil {
		return err
	}
	return loadDB(ctx, in.To, r, true)
}

type mailArgs struct {
	Source
	From string // info@example.com in the backup
	To   string // and here
}

func restoreMail(ctx context.Context, in mailArgs) error {
	if err := in.check(); err != nil {
		return err
	}
	from, err := mailFolder(in.From)
	if err != nil {
		return err
	}
	to, err := mailFolder(in.To)
	if err != nil {
		return err
	}
	if in.Stage == "" {
		if _, there, err := in.look(ctx, in.Snap, "/mail/"+from); err != nil || !there {
			return err // nobody ever wrote to this mailbox
		}
	} else if !exists(stageDir + "/" + in.Stage + "/files/mail/" + from) {
		return nil
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { pw.CloseWithError(in.tar(ctx, "/mail/"+from, pw)) }()
	return putMail(ctx, to, pr)
}

// mailFolder is where the mail of an address lies below the folder of all mail.
func mailFolder(address string) (string, error) {
	a, err := core.Email("address", address)
	if err != nil {
		return "", err
	}
	local, domain, _ := strings.Cut(a, "@")
	if err := core.MailLocal(local); err != nil {
		return "", err
	}
	return domain + "/" + local, nil
}

// putMail adds the messages of an archive to a mailbox that are not there yet.
func putMail(ctx context.Context, to string, r io.Reader) error {
	if !exists(vmail) {
		return core.Conflict(core.T("E-mail is not installed on this server.", "Bu sunucuda e-posta kurulu değil."))
	}
	box := vmail + "/" + to
	if err := run(ctx, "install", "-d", "-o", "vmail", "-g", "vmail", "-m", "0750", filepath.Dir(box), box); err != nil {
		return err
	}
	root, err := os.OpenRoot(box)
	if err != nil {
		return err
	}
	defer root.Close()
	have, err := lettersIn(root)
	if err != nil {
		return err
	}
	fr, fw := io.Pipe()
	defer fr.Close()
	go func() { fw.CloseWithError(onlyNew(fw, r, have)) }()
	return within(ctx, "vmail", vmail, `cd -- "$1" && `+unpack+`--skip-old-files`, []string{to}, fr)
}

// message is the name of a message without the marks for read, answered and so on.
func message(p string) string {
	name, _, _ := strings.Cut(path.Base(p), ":2,")
	return name
}

// testPlace makes a tiny backup and takes it away again. For SFTP it first asks for the key of the server.
func testPlace(ctx context.Context, r Repo) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	out := struct {
		HostKey string `json:"host_key,omitempty"`
		Print   string `json:"print,omitempty"`
	}{}
	if err := r.Place.Check(); err != nil {
		return nil, err
	}
	if r.Place.Kind == "local" && r.Place.Path != "" {
		if st, err := os.Lstat(r.Place.Path); err != nil || !st.IsDir() {
			return nil, core.Bad("path", core.T("There is no such folder on this server.", "Bu sunucuda böyle bir klasör yok."))
		}
		if _, err := write(r.Place.Path+"/"+placeMark, "Backups of "+brand.Name+" lie here. Without this file nothing is written.\n", 0o600); err != nil {
			return nil, core.Bad("path", core.T("This folder cannot be written.", "Bu klasöre yazılamıyor.")).With(err)
		}
	}
	if r.Place.Kind == "sftp" {
		key, print, err := bridge.HostKey(ctx, r.Place.Host, r.Place.Guard)
		if errors.Is(err, bridge.ErrInside) {
			return nil, errInside
		}
		if err != nil {
			return nil, core.Bad("host", core.T("This server does not answer to SSH.", "Bu sunucu SSH'a yanıt vermiyor.")).With(err)
		}
		if r.Place.HostKey == "" {
			r.Place.HostKey = key
		}
		out.HostKey, out.Print = r.Place.HostKey, print
	}
	defer r.alone()()
	short := 80 * time.Second
	err := r.do(ctx, true, job{in: strings.NewReader(time.Now().String()), out: io.Discard, most: short, tries: hurry}, "backup", "--stdin", "--stdin-filename", "test", "--host", "test")
	if err == nil {
		err = r.do(ctx, false, job{out: io.Discard, most: short, tries: hurry}, "forget", "--host", "test", "--group-by", "host", "--keep-last", "1", "--prune")
	}
	if te := (*toolError)(nil); errors.Is(err, context.DeadlineExceeded) && !errors.As(err, &te) {
		err = (&core.Error{Status: 502, Code: "place", Msg: core.T("This place does not answer. Check the address.", "Bu yer yanıt vermiyor. Adresi kontrol edin.")}).With(err)
	}
	return out, err
}

// Streams. The panel asks for a word first, because the way to a backup holds passwords and an address must not.

type pass struct {
	Source
	Path  string // what to send
	Put   bool   // or take: a file for a new backup
	until time.Time
}

func (t *pass) check() error {
	if t.Put {
		return t.Repo.check()
	}
	return t.Source.check()
}

var tickets sync.Map

func takeTicket(r *http.Request, put bool) (pass, error) {
	v, ok := tickets.LoadAndDelete(r.URL.Query().Get("ticket"))
	if !ok || v.(pass).Put != put || time.Now().After(v.(pass).until) {
		return pass{}, core.ErrNotFound
	}
	return v.(pass), nil
}

// vaultGet sends one file as it is, a folder as .tar.gz.
func (e *Engine) vaultGet(w http.ResponseWriter, r *http.Request) {
	t, err := takeTicket(r, false)
	if err != nil {
		fail(w, err)
		return
	}
	dir := true
	if at := path.Clean("/" + t.Path); at != "/" && t.Stage == "" {
		var one []Entry
		if one, dir, err = t.look(r.Context(), t.Snap, at); err == nil && !dir && len(one) == 0 {
			err = core.ErrNotFound
		}
		if err != nil {
			fail(w, err)
			return
		}
	}
	if dir {
		w.Header().Set("Content-Type", "application/gzip")
		z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		err = errors.Join(t.tar(r.Context(), t.Path, z), z.Close())
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		err = t.file(r.Context(), t.Path, w)
	}
	if err != nil {
		slog.Error("backup not sent", "err", err)
		panic(http.ErrAbortHandler) // half a file must not look like a whole one
	}
}

// vaultPut makes a backup of one file the panel sends: its own.
func (e *Engine) vaultPut(w http.ResponseWriter, r *http.Request) {
	t, err := takeTicket(r, true)
	if err == nil {
		defer t.alone()()
		if err = t.do(r.Context(), true, job{out: io.Discard}, "cat", "config"); err == nil {
			err = t.do(r.Context(), false, job{in: r.Body, out: io.Discard}, "backup", "--stdin", "--stdin-filename", PanelFile, "--host", "panel", "--tag", "panel")
		}
		if err == nil {
			err = t.thin(r.Context(), "panel", 14)
		}
	}
	if err != nil {
		fail(w, err)
	}
}

// PanelFile is the name of the backup of the panel itself.
const PanelFile = "panel.backup"
