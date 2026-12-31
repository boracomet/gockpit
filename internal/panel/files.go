package panel

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/wire"
)

// Files

func (p *Panel) homeOf(ctx context.Context, u *User, user int64) (*User, *wire.Client, error) {
	t, err := p.Person(ctx, u, user)
	if err != nil {
		return nil, nil, err
	}
	if !t.ready {
		return nil, nil, core.Conflict(core.T("The files appear once there is a first site.", "Dosyalar, ilk site açılınca görünür."))
	}
	c, err := p.Engine(ctx, t.Server)
	return &t, c, err
}

// looks are operations that change nothing.
var looks = []string{"list", "tree", "info", "size", "find", "clash", "read", "bin", "peek", "have"}

// adds are operations that need space.
var adds = []string{"write", "mkdir", "copy", "pack", "unpack", "fetch", "put", "part", "take"}

type fileCall struct {
	Account string `json:"account"`
	files.In
}

// fileAsk runs an operation in the home of t, who was looked up for u, the person that asks.
func (p *Panel) fileAsk(ctx context.Context, u, t *User, c *wire.Client, op string, in files.In, out any, log func(string)) error {
	in.Most, in.Keep, in.Days = 0, nil, 0
	var err error
	if in.Within, err = p.within(ctx, u); err != nil {
		return err
	}
	if in.Within != nil && (op == "list" || op == "tree") && above(in.Path) {
		return p.listOwn(ctx, u, t, c, op, in, out)
	}
	if err := fenced(op, in); err != nil {
		return err
	}
	if !slices.Contains(looks, op) {
		done, err := p.writing(ctx, t.ID)
		if err != nil {
			return err
		}
		defer done()
	}
	if slices.Contains(adds, op) {
		if in.Most, err = p.spare(ctx, t); err != nil {
			return err
		}
	}
	if err := c.Call(ctx, "files."+op, fileCall{t.Account, in}, out, log); err != nil {
		return err
	}
	if !slices.Contains(looks, op) {
		p.staleFiles(ctx, t.ID, append([]string{in.Path, in.To}, in.Paths...)...)
	}
	return nil
}

// FileCall runs an operation of the file manager in the home of somebody and waits for it.
func (p *Panel) FileCall(ctx context.Context, u *User, user int64, op string, in files.In, out any) error {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return err
	}
	return p.fileAsk(ctx, u, t, c, op, in, out, nil)
}

var fileWork = map[string]core.Text{
	"copy":   core.T("Copying %s", "%s kopyalanıyor"),
	"move":   core.T("Moving %s", "%s taşınıyor"),
	"remove": core.T("Deleting %s", "%s siliniyor"),
	"empty":  core.T("Emptying the bin", "Çöp kutusu boşaltılıyor"),
	"pack":   core.T("Packing %s", "%s paketleniyor"),
	"unpack": core.T("Unpacking %s", "%s açılıyor"),
	"fetch":  core.T("Loading %s", "%s indiriliyor"),
	"chmod":  core.T("Changing the rights of %s", "%s izinleri değiştiriliyor"),
	"own":    core.T("Repairing the owner of %s", "%s sahibi onarılıyor"),
}

// noted are operations somebody may ask about later: who did that?
var noted = []string{"move", "remove", "empty", "unpack", "fetch", "own"}

// FileWork runs an operation that can take long. What is over within a moment is answered at once; for the rest there is
// the number of a task.
func (p *Panel) FileWork(ctx context.Context, u *User, user int64, op string, in files.In) (out files.Done, task int64, err error) {
	title, ok := fileWork[op]
	if !ok {
		return out, 0, core.ErrNotFound
	}
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return out, 0, err
	}
	what := in.Path
	if len(in.Paths) > 0 {
		what = in.Paths[0]
	}
	if op == "fetch" {
		what = in.URL
		if a, err := url.Parse(in.URL); err == nil {
			what = a.Host + a.Path
		}
	}
	name := files.Look(path.Base(what))
	if n := len(in.Paths); n > 1 {
		name += " +" + strconv.Itoa(n-1)
	}
	if strings.Contains(title.EN, "%s") {
		title = core.Tf(title.EN, title.TR, name)
	}
	if slices.Contains(noted, op) {
		p.Audit(ctx, u, "files."+op, strings.TrimSpace(t.Account+" "+files.Look(what)))
	}
	var done files.Done
	task, err = p.Soon(ctx, u, title, fileLink(t.ID, in.To, in.Path), func(ctx context.Context, log func(string)) error {
		err := p.fileAsk(ctx, u, t, c, op, in, &done, log)
		if err == nil && done.Out > 0 {
			log(core.Tf("%d links or special files were left out.", "%d bağlantı ya da özel dosya atlandı.", done.Out).In(u.Locale))
		}
		return err
	})
	if task == 0 {
		out = done
	}
	return out, task, err
}

// fileLink leads to the folder where the result of some work is.
func fileLink(user int64, to, from string) string {
	at := to
	if at == "" {
		at = path.Dir(from)
	}
	if at == "" || at == "." || at == "/" {
		at = "sites"
	}
	return "/files?" + url.Values{"user": {strconv.FormatInt(user, 10)}, "path": {at}}.Encode()
}

// FileAcross copies or moves things from the files of one account to those of another. The person has to be allowed to
// see both. Nothing passes from one program to the other but the bytes of an archive, and each side sees only its own.
func (p *Panel) FileAcross(ctx context.Context, u *User, user, into int64, move bool, in files.In) (int64, error) {
	if user == into || len(in.Paths) == 0 || u.only("") != "" { // who looks after single websites has one account
		return 0, core.ErrNotFound
	}
	from, a, err := p.homeOf(ctx, u, user)
	if err != nil {
		return 0, err
	}
	to, b, err := p.homeOf(ctx, u, into)
	if err != nil {
		return 0, err
	}
	if in.Exists == "" {
		there := []string{}
		if err := p.fileAsk(ctx, u, to, b, "clash", files.In{Paths: in.Paths, To: in.To}, &there, nil); err != nil {
			return 0, err
		}
		if len(there) > 0 {
			return 0, &core.Error{Status: 409, Code: "exists", Msg: core.Tf("%s is already there.", "%s zaten var.", files.Look(there[0]))}
		}
		in.Exists = "both" // whatever comes in between keeps its name
	}
	if in.Exists == "skip" && move {
		return 0, core.Bad("exists", core.T("Nothing can be skipped when things move to another account.", "Başka bir hesaba taşırken atlama yapılamaz."))
	}
	op, title := "copy", fileWork["copy"]
	if move {
		op, title = "move", fileWork["move"]
	}
	name := files.Look(path.Base(in.Paths[0]))
	if n := len(in.Paths); n > 1 {
		name += " +" + strconv.Itoa(n-1)
	}
	p.Audit(ctx, u, "files."+op, from.Account+" "+files.Look(in.Paths[0])+" → "+to.Account+" "+files.Look(in.To))
	return p.Soon(ctx, u, core.Tf(title.EN, title.TR, name), fileLink(to.ID, in.To, ""), func(ctx context.Context, log func(string)) error {
		for _, id := range []int64{from.ID, to.ID} {
			if id == from.ID && !move {
				continue
			}
			done, err := p.writing(ctx, id)
			if err != nil {
				return err
			}
			defer done()
		}
		var s files.Size
		if err := p.fileAsk(ctx, u, from, a, "size", files.In{Paths: in.Paths}, &s, nil); err != nil {
			return err
		}
		most, err := p.spare(ctx, to)
		if err != nil {
			return err
		}
		if s.More {
			s.Bytes = 0
		}
		q := url.Values{"account": {from.Account}, "path": in.Paths, "kind": {"tar"}}
		body, _, err := a.Get(ctx, "files.all", q)
		if err != nil {
			return err
		}
		defer body.Close()
		var got files.Done
		if err := b.Send(ctx, "files.take", url.Values{"account": {to.Account}, "to": {in.To}, "exists": {in.Exists}, "most": {strconv.FormatInt(most, 10)}}, &counted{r: body, all: s.Bytes, what: name, log: log}, &got); err != nil {
			return err
		}
		if got.Out > 0 {
			log(core.Tf("%d links or special files were left out.", "%d bağlantı ya da özel dosya atlandı.", got.Out).In(u.Locale))
		}
		p.staleFiles(ctx, to.ID, in.To+"/x")
		if !move {
			return nil
		}
		// What moved goes to the bin and not away for good: links and closed folders may have been left out.
		return p.fileAsk(ctx, u, from, a, "remove", files.In{Paths: in.Paths}, nil, nil)
	})
}

// counted tells how much of a stream has passed.
type counted struct {
	r         io.Reader
	done, all int64
	what      string
	log       func(string)
	last      time.Time
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	if c.done += int64(n); time.Since(c.last) > 300*time.Millisecond {
		c.last = time.Now()
		c.log(wire.Step(c.done, max(c.all, 0), c.what))
	}
	return n, err
}

// FileGet reads a file, or n bytes of it from a place on. n is negative for the rest.
func (p *Panel) FileGet(ctx context.Context, u *User, user int64, name string, at, n int64) (io.ReadCloser, http.Header, error) {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return nil, nil, err
	}
	within, err := p.within(ctx, u)
	if err == nil {
		err = fenced("get", files.In{Path: name, Within: within})
	}
	if err != nil {
		return nil, nil, err
	}
	return c.Get(ctx, "files.get", url.Values{"account": {t.Account}, "within": within, "path": {name}, "at": {strconv.FormatInt(at, 10)}, "n": {strconv.FormatInt(n, 10)}})
}

// FileAll reads several things as one archive.
func (p *Panel) FileAll(ctx context.Context, u *User, user int64, paths []string, kind string) (io.ReadCloser, error) {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return nil, err
	}
	within, err := p.within(ctx, u)
	if err == nil {
		err = fenced("all", files.In{Paths: paths, Within: within})
	}
	if err != nil {
		return nil, err
	}
	r, _, err := c.Get(ctx, "files.all", url.Values{"account": {t.Account}, "within": within, "path": paths, "kind": {kind}})
	return r, err
}

// FilePut writes a file, whole or as one part of an upload.
func (p *Panel) FilePut(ctx context.Context, u *User, user int64, in files.In, part bool, r io.Reader, out any) error {
	t, c, err := p.homeOf(ctx, u, user)
	if err != nil {
		return err
	}
	done, err := p.writing(ctx, t.ID)
	if err != nil {
		return err
	}
	defer done()
	most, err := p.spare(ctx, t)
	if err != nil {
		return err
	}
	within, err := p.within(ctx, u)
	if err == nil {
		err = fenced("put", files.In{Path: in.Path, Within: within})
	}
	if err != nil {
		return err
	}
	q := url.Values{"account": {t.Account}, "within": within, "path": {in.Path}, "exists": {in.Exists}, "most": {strconv.FormatInt(most, 10)}}
	op := "files.put"
	if part {
		op = "files.part"
		q.Set("id", in.Name)
		q.Set("at", strconv.FormatInt(in.At, 10))
		q.Set("size", strconv.FormatInt(in.Size, 10))
	}
	if err := c.Send(ctx, op, q, r, out); err != nil {
		return err
	}
	if !part {
		p.staleFiles(ctx, t.ID, in.Path)
	}
	return nil
}

// FilePlace is an account whose files somebody can open, with its websites.
type FilePlace struct {
	User  int64      `json:"user"`
	Name  string     `json:"name"`
	Sites []SitePart `json:"sites"`
}

type SitePart struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// FilePlaces are the accounts and websites the windows of the file manager can show to u.
func (p *Panel) FilePlaces(ctx context.Context, u *User) ([]FilePlace, error) {
	me, err := p.Person(ctx, u, 0)
	if err != nil {
		return nil, err
	}
	all := []User{me}
	if u.Staff() {
		people, err := p.People(ctx, u, "")
		if err != nil {
			return nil, err
		}
		for _, t := range people {
			if t.ID != me.ID {
				all = append(all, t)
			}
		}
	}
	sites, err := p.Sites(ctx, u, 0)
	if err != nil {
		return nil, err
	}
	out := []FilePlace{}
	for _, t := range all {
		if !t.ready {
			continue
		}
		pl := FilePlace{User: t.ID, Name: t.Name, Sites: []SitePart{}}
		if pl.Name == "" {
			pl.Name = t.Email
		}
		for _, s := range sites {
			if s.User == t.ID {
				pl.Sites = append(pl.Sites, SitePart{s.Title(), path.Join("sites", s.Dir, s.Public)})
			}
		}
		out = append(out, pl)
	}
	return out, nil
}

// PHPOf is the version of PHP that runs the file of a website, "" when none does.
func (p *Panel) PHPOf(ctx context.Context, u *User, user int64, name string) string {
	rest, ok := strings.CutPrefix(name, "sites/")
	if !ok {
		return ""
	}
	dir, _, _ := strings.Cut(rest, "/")
	if user == 0 {
		user = u.ID
	}
	sites, err := p.Sites(ctx, u, user)
	if err != nil {
		return ""
	}
	for _, s := range sites {
		if s.Dir == dir {
			return s.PHP.Version
		}
	}
	return ""
}
