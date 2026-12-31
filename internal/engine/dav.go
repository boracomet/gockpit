package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Calendars and contacts for phones and programs, behind the door: door/dav.php with sabre/dav, which most others use too.
// It comes out of Baikal, whose archive has a published checksum; of that only the library is kept. Nothing runs while
// nobody asks.

const (
	davDir     = brand.Opt + "/dav"
	davNow     = davDir + "/now"
	davHome    = doorHome + "/dav"
	davRelease = "https://api.github.com/repos/sabre-io/Baikal/releases/latest"
)

// davAway are parts of the library for Baikal's own pages.
var davAway = []string{"bin/", "components/", "fortawesome/", "twbs/"}

func hasDav() bool { return exists(davNow+"/vendor/autoload.php") && newer(doorVersion(), "8.2") >= 0 }

func davVersion() string {
	to, err := os.Readlink(davNow)
	if err != nil {
		return ""
	}
	return filepath.Base(to)
}

// freshDav brings the library to its newest version. When that one does not answer, the old one comes back.
func (e *Engine) freshDav(ctx context.Context, log func(string)) error {
	if newer(doorVersion(), "8.2") < 0 {
		return nil // the library needs a newer PHP than this door has
	}
	version, url, sum, err := newestOf(ctx, davRelease, "https://github.com/sabre-io/", func(tag string) string { return "baikal-" + tag + ".zip" })
	if err != nil {
		return err
	}
	was := davVersion()
	if was != "" && newer(version, was) <= 0 {
		return nil
	}
	log("› sabre/dav (Baikal " + version + ")")
	raw, err := fetch(ctx, url, 60<<20)
	if err != nil {
		return err
	}
	if err := sameSum(url, raw, sum); err != nil {
		return err
	}
	if err := os.MkdirAll(davDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(davDir, ".new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := errors.Join(os.Chmod(tmp, 0o755), davUnpack(raw, tmp)); err != nil {
		return err
	}
	raw = nil
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := errors.Join(os.RemoveAll(davDir+"/"+version), os.Rename(tmp, davDir+"/"+version), davLink(version)); err != nil {
		return err
	}
	err = e.startDoor(ctx)
	if err == nil {
		err = systemctl(ctx, "restart", doorPHP) // it still holds the old files
	}
	if err == nil {
		err = davAnswers(ctx)
	}
	if err != nil {
		if was == "" {
			return errors.Join(err, os.Remove(davNow), os.RemoveAll(davDir+"/"+version))
		}
		slog.Error("the new version of calendars does not work, the old one stays", "version", version, "err", err)
		return errors.Join(err, davLink(was), systemctl(ctx, "restart", doorPHP), os.RemoveAll(davDir+"/"+version))
	}
	if was != "" {
		return os.RemoveAll(davDir + "/" + was)
	}
	return nil
}

func davLink(version string) error {
	tmp := davNow + ".new"
	_ = os.Remove(tmp)
	return errors.Join(os.Symlink(version, tmp), os.Rename(tmp, davNow))
}

// davUnpack writes the library of the archive into dir.
func davUnpack(raw []byte, dir string) error {
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	n := 0
files:
	for _, f := range z.File {
		name, ok := strings.CutPrefix(f.Name, "baikal/")
		in, lib := strings.CutPrefix(name, "vendor/")
		if !ok || !lib && name != "LICENSE" || !f.Mode().IsRegular() {
			continue
		}
		for _, a := range davAway {
			if strings.HasPrefix(in, a) {
				continue files
			}
		}
		if n++; n > 5000 || f.UncompressedSize64 > 8<<20 {
			return core.Bad("archive", core.T("The archive is larger than it should be.", "Arşiv olması gerekenden büyük."))
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		w, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			_ = r.Close()
			return err
		}
		_, err = io.Copy(w, io.LimitReader(r, 8<<20))
		if err := errors.Join(err, w.Close(), r.Close()); err != nil {
			return err
		}
	}
	if _, err := root.Stat("vendor/sabre/dav/lib/DAV/Server.php"); err != nil {
		return fmt.Errorf("no library in the archive: %w", err)
	}
	return nil
}

// davAnswers looks whether it asks for a password.
func davAnswers(ctx context.Context) error {
	var err error
	for range 20 {
		var req *http.Request
		if req, err = http.NewRequestWithContext(ctx, "PROPFIND", "http://127.0.0.1:"+strconv.Itoa(doorPort)+"/dav/", nil); err != nil {
			return err
		}
		req.Host = "webmail.localhost"
		req.Header.Set("X-Forwarded-Proto", "https")
		var res *http.Response
		if res, err = (&http.Client{Timeout: 10 * time.Second}).Do(req); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusUnauthorized && res.Header.Get("WWW-Authenticate") != "" {
				return nil
			}
			err = fmt.Errorf("calendars answer with %s", res.Status)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return err
}

// forgetDav deletes the calendars and contacts of a mailbox, or of all of a domain when local is empty.
func forgetDav(domain, local string) error {
	root, err := os.OpenRoot(davHome)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if local == "" {
		return root.RemoveAll(domain)
	}
	return errors.Join(root.RemoveAll(domain+"/"+local+".db"), root.RemoveAll(domain+"/"+local+".db-journal"))
}

// davTidy forgets addresses that typed wrong passwords long ago.
func davTidy() {
	files, _ := filepath.Glob(davHome + "/tries/*")
	for _, f := range files {
		if i, err := os.Lstat(f); err == nil && time.Since(i.ModTime()) > time.Hour {
			_ = os.Remove(f)
		}
	}
}
