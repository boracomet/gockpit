package engine

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
	"github.com/boracomet/gockpit/internal/s3"
)

// A backup is a folder: site.json, files.tar.gz and one file for every database.

// Backup describes one of them.
type Backup struct {
	Name      string     `json:"name"` // 20261231-030000
	Site      int64      `json:"site"`
	Size      int64      `json:"size"`
	At        int64      `json:"at"`
	Databases []Database `json:"databases"`
	Image     string     `json:"image,omitempty"` // the version of the image a container ran; the image itself is not in it
}

// Far is a storage outside this server that speaks S3.
type Far struct {
	Endpoint string `json:"endpoint" form:"endpoint"`
	Region   string `json:"region" form:"region"`
	Bucket   string `json:"bucket" form:"bucket"`
	Key      string `json:"key" form:"key"`
	Secret   string `json:"secret" form:"secret"`
}

type backupArgs struct {
	ID        int64
	Name      string
	Databases []Database
	Keep      int
	Far       *Far
	Files     bool // restore: the files too
}

var reBackup = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}$`)

func backupDir(account string, site int64) string {
	return filepath.Join(brand.Backups, account, siteName(site))
}

func (e *Engine) backups() {
	add(e, "backup.create", func(ctx context.Context, in backupArgs, log func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		for _, d := range in.Databases {
			if err := d.check(); err != nil {
				return nil, err
			}
			if d.Account != s.Account || d.Name == "" {
				return nil, core.ErrDenied
			}
		}
		b, err := makeBackup(ctx, &s, in.Databases, log)
		if err != nil {
			return nil, err
		}
		if in.Far != nil {
			log("› " + in.Far.Bucket)
			if err := sendFar(ctx, &s, b.Name, *in.Far); err != nil {
				return b, &core.Error{Status: 502, Code: "far", Msg: core.Tf("The backup is on this server, but the outside storage did not take it: %s", "Yedek bu sunucuda, ama dış depolama kabul etmedi: %s", err.Error())}
			}
		}
		return b, thin(s.Account, s.ID, in.Keep)
	})
	add(e, "backup.list", func(ctx context.Context, in struct{ ID int64 }, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		return listBackups(s.Account, s.ID)
	})
	add(e, "backup.remove", func(ctx context.Context, in backupArgs, _ func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		if !reBackup.MatchString(in.Name) {
			return nil, core.ErrNotFound
		}
		return nil, os.RemoveAll(filepath.Join(backupDir(s.Account, s.ID), in.Name))
	})
	add(e, "backup.restore", func(ctx context.Context, in backupArgs, log func(string)) (any, error) {
		s, err := siteByID(in.ID)
		if err != nil {
			return nil, err
		}
		if s.Kind == core.KindContainer {
			return nil, e.restoreContainer(ctx, &s, in, log)
		}
		return nil, e.restore(ctx, &s, in, log)
	})
}

func makeBackup(ctx context.Context, s *core.Site, dbs []Database, log func(string)) (*Backup, error) {
	b := &Backup{Name: time.Now().UTC().Format("20060102-150405"), Site: s.ID, At: time.Now().Unix(), Databases: []Database{}, Image: imageAt(s)}
	dir := backupDir(s.Account, s.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// A half-made backup never carries the name of a finished one.
	tmp, err := os.MkdirTemp(dir, ".new-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	into := func(name string, f func(w io.Writer) error) error {
		w, err := os.OpenFile(filepath.Join(tmp, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		return errors.Join(f(w), w.Sync(), w.Close())
	}
	log("› " + s.Dir)
	// The customer packs the own files, so a link in them cannot bring in anything else.
	if err := into("files.tar.gz", func(w io.Writer) error {
		return packAs(ctx, s, "tar --warning=no-file-changed -czf - --exclude=./.home/.cache --exclude=./.home/.npm --exclude=./"+pictures.Folder+" . || [ $? -eq 1 ]", nil, w, log)
	}); err != nil {
		return nil, err
	}
	for _, d := range dbs {
		log("› " + d.Name)
		d.Password = ""
		if err := into(d.Engine+"-"+d.Name+".sql.gz", func(w io.Writer) error { return dumpDB(ctx, d, w) }); err != nil {
			return nil, err
		}
		b.Databases = append(b.Databases, d)
	}
	if b.Size, err = sizeOf(tmp); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if err := into("site.json", func(w io.Writer) error { _, err := w.Write(raw); return err }); err != nil {
		return nil, err
	}
	return b, os.Rename(tmp, filepath.Join(dir, b.Name))
}

func sizeOf(dir string) (n int64, err error) {
	all, err := os.ReadDir(dir)
	for _, f := range all {
		if st, err := f.Info(); err == nil {
			n += st.Size()
		}
	}
	return n, err
}

func listBackups(account string, site int64) ([]Backup, error) {
	files, err := filepath.Glob(backupDir(account, site) + "/*/site.json")
	if err != nil {
		return nil, err
	}
	out := []Backup{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		var b Backup
		if err != nil || json.Unmarshal(raw, &b) != nil {
			continue
		}
		b.Name = filepath.Base(filepath.Dir(f))
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b Backup) int { return strings.Compare(b.Name, a.Name) })
	return out, nil
}

// thin keeps the newest backups.
func thin(account string, site int64, keep int) error {
	if keep <= 0 {
		return nil
	}
	all, err := listBackups(account, site)
	if err != nil {
		return err
	}
	for _, b := range all[min(keep, len(all)):] {
		if err := os.RemoveAll(filepath.Join(backupDir(account, site), b.Name)); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) restore(ctx context.Context, s *core.Site, in backupArgs, log func(string)) error {
	if !reBackup.MatchString(in.Name) {
		return core.ErrNotFound
	}
	dir := filepath.Join(backupDir(s.Account, s.ID), in.Name)
	broken := core.Conflict(core.T("This backup is damaged, so nothing was changed.", "Bu yedek bozuk, bu yüzden hiçbir şey değiştirilmedi."))
	if in.Files {
		if err := run(ctx, "gzip", "-t", dir+"/files.tar.gz"); err != nil {
			return broken.With(err)
		}
	}
	for _, d := range in.Databases {
		if err := d.check(); err != nil {
			return err
		}
		if d.Account != s.Account {
			return core.ErrDenied
		}
		if err := run(ctx, "gzip", "-t", dir+"/"+d.Engine+"-"+d.Name+".sql.gz"); err != nil {
			return broken.With(err)
		}
	}
	if in.Files {
		log("› " + s.Dir)
		f, err := os.Open(dir + "/files.tar.gz")
		if err != nil {
			return err
		}
		defer f.Close()
		// The copies of the pictures are made anew from what comes back. None is made while that happens.
		if s.Pictures {
			defer e.albums.watch(s)
			if err := e.dropPictures(ctx, s); err != nil {
				return err
			}
		}
		if err := packAs(ctx, s, "find . -mindepth 1 -maxdepth 1 ! -name .home -exec rm -rf {} + && tar -xzf - --exclude=./"+pictures.Folder, f, nil, log); err != nil {
			return err
		}
	}
	for _, d := range in.Databases {
		log("› " + d.Name)
		f, err := os.Open(dir + "/" + d.Engine + "-" + d.Name + ".sql.gz")
		if err != nil {
			return err
		}
		r, err := unzipped(f)
		if err == nil {
			err = loadDB(ctx, d, r, true)
		}
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	if s.Kind == core.KindPHP || s.Kind.App() && !s.App.Stopped {
		return e.startUnit(ctx, s, true, log)
	}
	return nil
}

func sendFar(ctx context.Context, s *core.Site, name string, far Far) error {
	f, err := os.CreateTemp(backupDir(s.Account, s.ID), ".send-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := packBackup(filepath.Join(backupDir(s.Account, s.ID), name), f); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	bucket := &s3.Bucket{Endpoint: far.Endpoint, Region: far.Region, Name: far.Bucket, AccessKey: far.Key, Secret: far.Secret}
	return bucket.Put(ctx, brand.Bin+"/"+s.Account+"/"+s.Domain+"/"+name+".tar", st.Size(), func(off, n int64) io.Reader { return io.NewSectionReader(f, off, n) })
}

func packBackup(dir string, w io.Writer) error {
	t := tar.NewWriter(w)
	all, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, x := range all {
		err := func() error {
			f, err := os.Open(filepath.Join(dir, x.Name()))
			if err != nil {
				return err
			}
			defer f.Close()
			st, err := f.Stat()
			if err != nil {
				return err
			}
			if err := t.WriteHeader(&tar.Header{Name: x.Name(), Size: st.Size(), Mode: 0o600, ModTime: st.ModTime()}); err != nil {
				return err
			}
			_, err = io.CopyN(t, f, st.Size())
			return err
		}()
		if err != nil {
			return err
		}
	}
	return t.Close()
}

func (e *Engine) backupGet(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	name := r.URL.Query().Get("name")
	s, err := siteByID(id)
	if err != nil || !reBackup.MatchString(name) || !exists(filepath.Join(backupDir(s.Account, s.ID), name)) {
		fail(w, core.ErrNotFound)
		return
	}
	_ = packBackup(filepath.Join(backupDir(s.Account, s.ID), name), w)
}

var rePart = regexp.MustCompile(`^(site\.json|files\.tar\.gz|(mariadb|postgresql)-[a-z][a-z0-9_]{1,47}\.sql\.gz)$`)

// backupPut takes back a backup somebody downloaded earlier.
func (e *Engine) backupPut(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	err := func() error {
		s, err := siteByID(id)
		if err != nil {
			return err
		}
		dir := backupDir(s.Account, s.ID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		tmp, err := os.MkdirTemp(dir, ".new-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		bad := core.Conflict(core.T("This is not a backup of this panel.", "Bu, bu panelin bir yedeği değil."))
		for t := tar.NewReader(r.Body); ; {
			h, err := t.Next()
			if err == io.EOF {
				break
			}
			if err != nil || !rePart.MatchString(h.Name) || h.Typeflag != tar.TypeReg {
				return bad.With(err)
			}
			f, err := os.OpenFile(filepath.Join(tmp, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, t)
			if err = errors.Join(err, f.Close()); err != nil {
				return err
			}
		}
		if !exists(tmp+"/site.json") || !exists(tmp+"/files.tar.gz") {
			return bad
		}
		return os.Rename(tmp, filepath.Join(dir, time.Now().UTC().Format("20060102-150405")))
	}()
	if err != nil {
		fail(w, err)
	}
}
