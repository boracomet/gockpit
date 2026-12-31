package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
)

// Files of a server that has no panel we know, or none at all, are copied over SFTP or FTP.

type fetchArgs struct {
	bridge.Login
	Stage string `json:"stage"`
	Path  string `json:"path"` // the folder over there
}

// fetchImport copies a folder into the import. What arrives goes the same way as the content of an archive.
func (e *Engine) fetchImport(ctx context.Context, in fetchArgs, log func(string)) (out any, err error) {
	root, err := openStage(in.Stage)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if strings.ContainsAny(in.Path, "\r\n\x00") || len(in.Path) > 1000 {
		return nil, core.Bad("path", core.T("This folder has a name that cannot be used.", "Bu klasörün adı kullanılamıyor."))
	}
	for _, d := range []string{"raw", "archive"} {
		if err := root.RemoveAll(d); err != nil {
			return nil, err
		}
	}
	u, err := roomFor(root)
	if err != nil {
		return nil, err
	}
	far, print, err := in.Connect(ctx)
	if err != nil {
		return nil, farError(ctx, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = far.Close() })
	defer func() {
		if stop() {
			_ = far.Close()
		}
	}()
	if print != "" {
		log("  " + in.Host + ": " + print)
	}
	if err := u.root.Mkdir("raw", 0o755); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = root.RemoveAll("raw")
		}
	}()
	at := strings.TrimSpace(in.Path)
	if at == "" {
		at = "."
	}
	if _, err := far.List(at); err != nil && path.IsAbs(at) && !broken(err) { // as seen from the folder of the user
		at = strings.TrimLeft(at, "/")
	}
	c := copier{unpacker: u, ctx: ctx, far: far, log: log, files: u.files}
	if err := c.dir(path.Clean(at), "raw/site", 0); err != nil {
		return nil, farError(ctx, err)
	}
	if u.files >= c.files-1 { // only the folder itself
		return nil, core.Bad("path", core.T("This folder is empty.", "Bu klasör boş."))
	}
	c.say(true)
	// The links wait here until the files are looked at.
	return nil, root.WriteFile("links.json", mustJSON(u.links), 0o600)
}

// mostNames may wait at once in the folders above the one that is being copied.
const mostNames = 300_000

type copier struct {
	*unpacker
	ctx   context.Context
	far   bridge.Far
	log   func(string)
	files int
	names int // that wait in memory
	last  time.Time
}

func (c *copier) say(now bool) {
	if now || time.Since(c.last) > 5*time.Second {
		c.last = time.Now()
		c.log("  " + strconv.Itoa(c.files-c.unpacker.files) + " · " + strconv.FormatInt(c.wrote>>20, 10) + " MB")
	}
}

func (c *copier) dir(from, to string, deep int) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if deep > mostDepth {
		c.odd++
		return nil
	}
	all, err := c.far.List(from)
	if err != nil {
		if deep > 0 && !broken(err) { // a folder nobody may read
			c.odd++
			return nil
		}
		return err
	}
	if c.names += len(all); c.names > mostNames {
		return errTooMany
	}
	defer func() { c.names -= len(all) }()
	if err := c.unpacker.dir(to); err != nil {
		return err
	}
	for _, x := range all {
		name := tame(x.Name)
		if name == "" || strings.Contains(name, "/") || name != x.Name {
			c.odd++
			continue
		}
		a, b := path.Join(from, name), to+"/"+name
		switch {
		case x.Mode.IsDir():
			err = c.dir(a, b, deep+1)
		case x.Mode&fs.ModeSymlink != 0:
			err = c.link(b, x.Target)
		case x.Mode.IsRegular():
			err = c.one(a, b, x)
		default:
			c.odd++
		}
		if err != nil {
			return err
		}
		c.say(false)
	}
	return nil
}

func (c *copier) one(from, to string, x bridge.FarFile) error {
	r, err := c.far.Open(from)
	if err != nil {
		if broken(err) {
			return err
		}
		c.odd++
		return nil
	}
	err = c.file(to, r, farInfo{x})
	if e := r.Close(); err == nil && e != nil && broken(e) {
		err = e
	}
	return err
}

// broken tells a line that is gone from a file nobody may read.
func broken(err error) bool {
	var n net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.As(err, &n)
}

// farInfo shows a file of the other server as one of the own.
type farInfo struct{ x bridge.FarFile }

func (f farInfo) Name() string       { return f.x.Name }
func (f farInfo) Size() int64        { return 0 }
func (f farInfo) Mode() fs.FileMode  { return f.x.Mode }
func (f farInfo) ModTime() time.Time { return f.x.Time }
func (f farInfo) IsDir() bool        { return f.x.Mode.IsDir() }
func (f farInfo) Sys() any           { return nil }

func farError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ce *core.Error
	if errors.As(err, &ce) {
		return err
	}
	return (&core.Error{Status: 502, Code: "far", Msg: core.T("The files could not be copied from the other server. Check its address and the folder.", "Dosyalar öteki sunucudan kopyalanamadı. Adresini ve klasörü denetleyin.")}).With(err)
}

// fetched counts the files that were copied and reads their links.
func (i *importer) fetched() error {
	raw, err := i.root.ReadFile("links.json")
	if err != nil {
		return core.Bad("file", core.T("Send an archive first.", "Önce bir arşiv gönderin.")).With(err)
	}
	if err := json.Unmarshal(raw, &i.links); err != nil {
		return err
	}
	return fs.WalkDir(i.root.FS(), "raw", func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		i.files--
		if st, err := d.Info(); err == nil && st.Mode().IsRegular() {
			i.wrote += st.Size() // the disk has them already
		}
		return i.ctx.Err()
	})
}
