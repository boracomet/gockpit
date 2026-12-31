package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/foreign"
)

// Moving in from another panel. An archive comes into a folder only root may enter, is read and laid out like a backup
// of our own there, and then comes back the same way as one.

// An import nobody finished goes away after a week.
const stageDays = 7

type importArgs struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	Most   int64  `json:"most"` // bytes this account may use; 0 means what the disk has
	foreign.From
	Account string   `json:"account"`
	Taken   []string `json:"taken"` // names of databases, their users and FTP accounts it has already
	File    string   `json:"file"`  // an archive that lies on this server; only administrators name one
}

func stagePath(id string) (string, error) {
	if !reStage.MatchString(id) {
		return "", core.ErrNotFound
	}
	return stageDir + "/" + id, nil
}

// spare is what an import may put on the disk without filling it.
func spare(dir string, most int64) (int64, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return 0, err
	}
	free := int64(fs.Bavail)*int64(fs.Bsize) - 2<<30
	if most > 0 {
		free = min(free, most)
	}
	if free <= 0 {
		return 0, core.Conflict(core.T("There is not enough free space on this server for an import.", "Bu sunucuda içe aktarma için yeterli boş yer yok."))
	}
	return free, nil
}

func (e *Engine) imports() {
	add(e, "import.open", func(ctx context.Context, in importArgs, log func(string)) (any, error) {
		dir, err := stagePath(in.ID)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		most, err := spare(dir, in.Most)
		if err != nil {
			return nil, err
		}
		o := foreign.Options{Most: most, Domain: in.Domain}
		if in.File != "" {
			if err := bringFile(in.File, dir+"/"+foreign.Archive, most); err != nil {
				return nil, err
			}
		}
		if in.Host != "" {
			ctx, cancel := context.WithTimeout(ctx, 12*time.Hour)
			defer cancel()
			if o.Was, o.Lost, err = foreign.Fetch(ctx, dir, in.From, most, log); err != nil {
				return nil, err
			}
		}
		f, err := foreign.Read(dir, o, log)
		if err != nil {
			return nil, err
		}
		return f, ctx.Err()
	})
	add(e, "import.add", func(_ context.Context, in importArgs, log func(string)) (any, error) {
		dir, err := stagePath(in.ID)
		if err != nil {
			return nil, err
		}
		most, err := spare(dir, in.Most)
		if err != nil {
			return nil, err
		}
		return foreign.Add(dir, foreign.Options{Most: most}, log)
	})
	add(e, "import.fit", func(_ context.Context, in importArgs, _ func(string)) (any, error) {
		dir, err := stagePath(in.ID)
		if err != nil {
			return nil, err
		}
		return foreign.Fit(dir, in.Account, in.Taken)
	})
	add(e, "import.drop", func(_ context.Context, in importArgs, _ func(string)) (any, error) {
		dir, err := stagePath(in.ID)
		if err != nil {
			return nil, err
		}
		return nil, os.RemoveAll(dir)
	})
	go func() {
		for {
			sweepStages(stageDir, time.Now())
			time.Sleep(6 * time.Hour)
		}
	}()
}

// bringFile takes an archive that is on this server already. A second name for it costs no space.
func bringFile(from, to string, most int64) error {
	from = filepath.Clean(from)
	none := core.Bad("file", core.T("There is no such file on this server.", "Bu sunucuda böyle bir dosya yok."))
	st, err := os.Lstat(from)
	if err != nil || !filepath.IsAbs(from) || !st.Mode().IsRegular() {
		return none
	}
	_ = os.Remove(to)
	if os.Link(from, to) == nil {
		return nil
	}
	if st.Size() > most {
		return core.Conflict(core.T("This file is too large for the space there is.", "Bu dosya var olan alana sığmıyor."))
	}
	in, err := os.OpenFile(from, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return none
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(in, most))
	return errors.Join(err, out.Close())
}

func sweepStages(dir string, now time.Time) {
	all, _ := os.ReadDir(dir)
	for _, d := range all {
		if st, err := d.Info(); err == nil && reStage.MatchString(d.Name()) && now.Sub(st.ModTime()) > stageDays*24*time.Hour {
			_ = os.RemoveAll(filepath.Join(dir, d.Name()))
		}
	}
}

// importPut takes an archive, or the dump of a database that belongs to it, as it comes in.
func (e *Engine) importPut(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	err := func() error {
		dir, err := stagePath(q.Get("id"))
		if err != nil {
			return err
		}
		name := foreign.Archive
		if q.Get("what") == "dump" {
			name = foreign.Dump
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		most, _ := strconv.ParseInt(q.Get("most"), 10, 64)
		if most, err = spare(dir, most); err != nil {
			return err
		}
		f, err := os.OpenFile(dir+"/"+name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r.Body, most+1))
		if err = errors.Join(err, f.Close()); err == nil && n > most {
			err = core.Conflict(core.T("This file is too large for the space there is.", "Bu dosya var olan alana sığmıyor."))
		}
		if err != nil {
			_ = os.Remove(dir + "/" + name)
		}
		return err
	}()
	if err != nil {
		fail(w, err)
	}
}
