package engine

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/pictures"
)

// Smaller pictures. The engine only looks at names, sizes and times of the files of a site, about once a minute. When
// something is new it starts a short run of the same program as the customer, see the package pictures. One runs at a
// time, whatever the number of sites, and when no site uses it nothing runs and nothing looks.

const (
	lookEvery   = time.Minute
	pictureTurn = 45 * time.Second // of one site, before another one has its turn
	pictureRest = 15 * time.Minute // after trouble
)

// Pictures is what the smaller copies of a site bring.
type Pictures struct {
	pictures.Result
	At   int64     `json:"at"`             // when somebody last looked after them, 0: not yet
	Busy bool      `json:"busy,omitempty"` // more are being made
	Why  core.Text `json:"why,omitzero"`   // why no more are made
}

// Percent is how much less visitors download for the pictures that have a copy.
func (p Pictures) Percent() int {
	if p.Before <= 0 {
		return 0
	}
	return int((p.Before - p.After) * 100 / p.Before)
}

type pictureState struct {
	pictures.Result
	At      int64  `json:"at"`
	Trouble string `json:"trouble,omitempty"`
}

type album struct {
	due  time.Time // of the next look
	look uint64
	todo bool      // something is new
	left bool      // copies are still to be made
	last time.Time // when it had its turn
	rest time.Time // nothing before that
}

type albums struct {
	mu   sync.Mutex
	turn sync.Mutex // held while a program works in the folder of a site
	list map[int64]*album
	wake chan struct{}
}

func (a *albums) ring() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// watch looks after the pictures of a site from now on, or no longer.
func (a *albums) watch(s *core.Site) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !s.Pictures || s.Suspended {
		delete(a.list, s.ID)
		return
	}
	if a.list == nil {
		a.list = map[int64]*album{}
	}
	a.list[s.ID] = &album{todo: true}
	a.ring()
}

// again lets the next look come at once, for all sites.
func (a *albums) again() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, x := range a.list {
		x.due = time.Time{}
	}
	a.ring()
}

func (a *albums) drop(id int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.list, id)
}

func (a *albums) has(id int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.list[id] != nil
}

func (a *albums) fresh(id int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.list[id] != nil && a.list[id].last.IsZero()
}

func pictureUnit(id int64) string { return fmt.Sprintf("%s-pictures-%d.service", brand.Bin, id) }

// dropPictures takes the copies of a site away. They are the customer's own files, and what is there may be a link.
func (e *Engine) dropPictures(ctx context.Context, s *core.Site) error {
	e.albums.drop(s.ID)
	_ = systemctl(ctx, "stop", pictureUnit(s.ID))
	e.albums.turn.Lock()
	defer e.albums.turn.Unlock()
	_ = os.Remove(statePath("pictures", siteName(s.ID)))
	root, err := os.OpenRoot(siteDir(s))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(pictures.Folder)
}

// isCopies tells whether a path in the home folder of a customer is where the copies of a site lie.
func isCopies(name string) bool {
	ok, _ := path.Match("sites/*/"+pictures.Folder, name)
	return ok
}

// copiesFree refuses a site that has a folder of that name for something else: what has no picture beside it is taken away.
func copiesFree(s *core.Site) error {
	root, err := os.OpenRoot(siteDir(s))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(pictures.Folder); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if st, err := root.Lstat(pictures.Folder + "/index.json"); err == nil && st.Mode().IsRegular() {
		return nil // left over from us
	}
	return core.Conflict(core.Tf("The site already has something with the name %s. Give it another name first, the copies would be put there.", "Sitede zaten %s adında bir şey var. Önce onun adını değiştirin, kopyalar oraya konur.", pictures.Folder))
}

// ruled tells whether the web server of a site gives out copies without looking into the .htaccess files first.
func ruled(s *core.Site) bool { return s.Kind == core.KindPHP && seen(*s).LiteSpeed() }

// Pictures looks after the smaller copies until ctx ends.
func (e *Engine) Pictures(ctx context.Context) {
	for {
		wait := e.pictureStep(ctx, time.Now())
		var t <-chan time.Time
		if wait >= 0 {
			t = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-e.albums.wake:
		case <-t:
		}
	}
}

// pictureStep looks at the sites whose time has come, lets one of them have its turn and says when to come back; less than
// nothing means not before somebody rings.
func (e *Engine) pictureStep(ctx context.Context, now time.Time) time.Duration {
	a := &e.albums
	a.mu.Lock()
	var due []int64
	for id, x := range a.list {
		if !x.due.After(now) {
			due = append(due, id)
		}
	}
	a.mu.Unlock()
	for _, id := range due {
		s, err := siteByID(id)
		if err != nil {
			a.drop(id)
			continue
		}
		began := time.Now()
		look, err := albumPrint(ctx, &s)
		took := time.Since(began)
		a.mu.Lock()
		if x := a.list[id]; x != nil {
			// A folder that takes long to look through is looked at less often.
			x.due = began.Add(max(lookEvery, 200*took))
			if err == nil && look != x.look {
				x.look, x.todo, x.rest = look, true, time.Time{}
			}
		}
		a.mu.Unlock()
	}
	if id, long := a.next(now); id != 0 {
		e.pictureTurn(ctx, id, long)
		return 0
	}
	return a.wait(time.Now())
}

// albumPrint is another number when something about the pictures changed or their copies are gone.
func albumPrint(ctx context.Context, s *core.Site) (uint64, error) {
	r := ruled(s)
	n, err := pictures.Look(ctx, siteDir(s), s.Public, r)
	if r {
		n++
	}
	if _, serr := os.Lstat(filepath.Join(siteDir(s), pictures.Folder, "index.json")); serr != nil {
		n = ^n
	}
	return n, err
}

// next chooses the site whose turn it is. Changes go first, because an old copy must not stay for long.
func (a *albums) next(now time.Time) (id int64, long time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var best *album
	for i, x := range a.list {
		if !x.todo && !x.left || x.rest.After(now) {
			continue
		}
		if best == nil || x.todo && !best.todo || x.todo == best.todo && x.last.Before(best.last) {
			best, id = x, i
		}
	}
	if best == nil {
		return 0, 0
	}
	if !best.todo {
		long = pictureTurn
	}
	best.todo = false
	return id, long
}

func (a *albums) wait(now time.Time) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.list) == 0 {
		return -1
	}
	at := now.Add(24 * time.Hour)
	for _, x := range a.list {
		if x.due.Before(at) {
			at = x.due
		}
		if (x.todo || x.left) && x.rest.Before(at) {
			at = x.rest
		}
	}
	return max(at.Sub(now), time.Second)
}

func (e *Engine) pictureTurn(ctx context.Context, id int64, long time.Duration) {
	a := &e.albums
	a.turn.Lock()
	defer a.turn.Unlock()
	if !a.has(id) {
		return
	}
	s, err := siteByID(id)
	if err != nil {
		return
	}
	if a.fresh(id) {
		_ = systemctl(ctx, "stop", pictureUnit(id)) // of an engine that ended meanwhile
	}
	st := pictureState{At: time.Now().Unix()}
	if was, err := load[pictureState]("pictures", siteName(id)); err == nil {
		st.Result = was.Result
	}
	r, err := runPictures(ctx, &s, long)
	switch {
	case ctx.Err() != nil, !a.has(id): // the engine ends, or the copies are taken away just now
		return
	case !exists(pictures.Encoders["webp"]):
		st.Trouble = "program"
	case err != nil:
		st.Trouble = "failed"
		slog.Error("smaller pictures not made", "site", s.Domain, "err", err)
	case r.Full:
		st.Trouble = "full"
	}
	if err == nil {
		st.Result = r
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	x := a.list[id]
	if x == nil { // switched off meanwhile
		return
	}
	x.last = time.Now()
	x.left = st.Left > 0
	if st.Trouble != "" {
		x.left, x.rest = true, time.Now().Add(pictureRest)
	}
	if err := save("pictures", siteName(id), st); err != nil {
		slog.Error("state of the pictures not saved", "err", err)
	}
}

// runPictures starts the program that makes the copies: as the customer, in the group and with the limits of the customer,
// without network, and the first to go when memory gets short.
func runPictures(ctx context.Context, s *core.Site, long time.Duration) (r pictures.Result, err error) {
	memory, cpu := 512, 100
	if a, err := load[core.Account]("accounts", s.Account); err == nil {
		// The site itself needs the other half.
		if a.RAM > 0 {
			memory = min(memory, max(a.RAM/2, 64))
		}
		if a.CPU > 0 {
			cpu = min(cpu, max(a.CPU/2, 10))
		}
	}
	secs := int(long / time.Second)
	args := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + pictureUnit(s.ID), "--description=" + brand.Name + " smaller pictures of " + s.Domain}
	for _, p := range append(sandbox(s), "RuntimeMaxSec="+strconv.Itoa(secs+300), "TimeoutStopSec=10", "PrivateNetwork=yes", "MemoryMax="+strconv.Itoa(memory)+"M", "CPUQuota="+strconv.Itoa(cpu)+"%",
		"CPUWeight=1", "IOWeight=1", "Nice=19", "IOSchedulingClass=idle", "OOMScoreAdjust=900", "OOMPolicy=continue", "TasksMax=64", "LimitCORE=0") {
		args = append(args, "-p", p)
	}
	args = append(args, itself, pictures.Command, siteDir(s), s.Public, strconv.Itoa(secs))
	if ruled(s) {
		args = append(args, pictures.Ruled)
	}
	out := &few{left: 4 << 10}
	if err := (cmd{name: "systemd-run", args: args, out: out}).run(ctx); err != nil {
		return r, err
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return r, err
	}
	r.Sane()
	return r, nil
}

// few keeps the first bytes and forgets the rest.
type few struct {
	bytes.Buffer
	left int
}

func (f *few) Write(b []byte) (int, error) {
	n := min(len(b), f.left)
	f.left -= n
	_, _ = f.Buffer.Write(b[:n])
	return len(b), nil
}

// picturesNow is what the page of a site says about them.
func (e *Engine) picturesNow(s *core.Site) *Pictures {
	if !s.Pictures {
		return nil
	}
	st, _ := load[pictureState]("pictures", siteName(s.ID))
	p := &Pictures{Result: st.Result, At: st.At}
	switch st.Trouble {
	case "full":
		p.Why = core.T("There is no room for more copies.", "Daha fazla kopya için yer yok.")
	case "program":
		p.Why = core.T("The program that makes the copies is missing. Install “WebP, AVIF” under Software.", "Kopyaları hazırlayan program eksik. Yazılımlar altından “WebP, AVIF” kurun.")
	case "failed":
		p.Why = core.T("The copies could not be made. The panel tries again in a few minutes.", "Kopyalar hazırlanamadı. Panel birkaç dakika içinde yeniden dener.")
	}
	p.Busy = p.Why == core.Text{} && !s.Suspended && (p.Left > 0 || p.At == 0)
	return p
}

// copies is what a web server has to know to give out the smaller pictures of a site.
type copies struct {
	Dir   string // the folder of the site
	Root  string // the public one
	To    string // where the copies lie
	Keep  int    // seconds a browser keeps a JPEG, when the site says so
	Ruled bool
	Skip  []string // LiteSpeed: folders with a password, as patterns
	Realm string   // LiteSpeed: the password of the whole site
	At    string   // LiteSpeed: the address of the copies
}

func copiesOf(s *core.Site) *copies {
	if !s.Pictures || !s.OpensFiles() || s.Suspended {
		return nil
	}
	c := &copies{Dir: siteDir(s), Root: filepath.Join(siteDir(s), s.Public), To: filepath.Join(siteDir(s), pictures.Folder), Ruled: s.Kind == core.KindPHP && s.LiteSpeed()}
	if s.LiteSpeed() || front() == "openlitespeed" || front() == "litespeed" {
		var err error
		if c.At, err = lsAddress(s.ID); err != nil {
			slog.Error("the copies of pictures have no address", "site", s.ID, "err", err)
			return nil
		}
	}
	for _, k := range s.Rules.Keep {
		if k.Type == "image/jpeg" || k.Type == "image/png" {
			c.Keep = max(c.Keep, k.Time)
		}
	}
	return c
}

var pictureKinds = []string{"avif", "webp"}

// Cloudflare keeps one answer for everybody, whatever Vary says, so it gets the original.

// Apache writes the rules for Apache. A copy goes out only where the original itself would have: Apache first asks itself
// what it would do with the address, so passwords, blocks and rules of .htaccess files count as before.
func (c *copies) Apache() string {
	var b strings.Builder
	b.WriteString("# Pictures as AVIF or WebP for browsers that know it\nRewriteEngine On\n")
	for _, k := range pictureKinds {
		fmt.Fprintf(&b, `RewriteCond %%{REQUEST_URI} "\.(?:jpe?g|png)$" [NC]
RewriteCond %%{HTTP:CF-Ray} ^$
RewriteCond %%{HTTP_ACCEPT} image/%[1]s
RewriteCond "%[2]s%%{REQUEST_URI}" -f
RewriteCond "%[3]s/%[1]s%%{REQUEST_URI}" -f
RewriteCond %%{REQUEST_URI} -U
RewriteCond "%%{LA-U:REQUEST_FILENAME}|%[2]s%%{REQUEST_URI}" "^(.+)\|\1$"
RewriteRule ^ "%[3]s/%[1]s%%{REQUEST_URI}" [T=image/%[1]s,NS,END]
`, k, c.Root, c.To)
	}
	fmt.Fprintf(&b, "<Directory %s>\n\tOptions SymLinksIfOwnerMatch\n\tAllowOverride None\n\tRequire all granted\n", c.To)
	if c.Keep > 0 {
		b.WriteString("\tExpiresActive On\n")
		for _, k := range pictureKinds {
			fmt.Fprintf(&b, "\tExpiresByType image/%s \"access plus %d seconds\"\n", k, c.Keep)
		}
	}
	b.WriteString("</Directory>\n<LocationMatch \"(?i)\\.(?:jpe?g|png)$\">\n\tHeader merge Vary Accept\n</LocationMatch>\n")
	return b.String()
}

// The rules of LiteSpeed lead to a folder below /.panel/, because it needs an address to know the kind of a file by. Nobody
// may ask for one from outside: the rules of the site would not have been asked. The first rule refuses it, and should that
// ever read an address in another way than LiteSpeed does, the name of the folder cannot be guessed.
const lsPictures = "/.panel/pictures-"

var lsSecret sync.Mutex

// lsKey is the secret of this server the names are made of.
var lsKey = func() (string, error) {
	lsSecret.Lock()
	defer lsSecret.Unlock()
	type secret struct {
		Key string `json:"key"`
	}
	k, err := load[secret]("web", "pictures")
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return "", err
	}
	if k.Key != "" {
		return k.Key, nil
	}
	k.Key = rand.Text()
	return k.Key, save("web", "pictures", k)
}

// lsAddress is another one for each site, so that nobody learns that of a neighbour from the own.
func lsAddress(id int64) (string, error) {
	key, err := lsKey()
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(siteName(id)))
	return lsPictures + hex.EncodeToString(h.Sum(nil)[:16]) + "/", nil
}

func (c *copies) LsGuard() string {
	if c == nil {
		return ""
	}
	return "RewriteCond %{REQUEST_URI} /\\.panel/(.*/)?pictures [NC]\nRewriteRule .* - [F,L]\n"
}

func (c *copies) LsRules() string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	rule := func(to string, asks ...string) {
		b.WriteString("RewriteCond %{REQUEST_URI} \\.(jpe?g|png)$ [NC]\n")
		for _, f := range c.Skip {
			b.WriteString("RewriteCond %{REQUEST_URI} !^" + f + "\n")
		}
		if c.Ruled {
			b.WriteString("RewriteCond " + c.To + "/" + pictures.Ruled + " -f\n")
		}
		b.WriteString("RewriteCond " + c.Root + "%{REQUEST_URI} -f\n")
		for _, a := range asks {
			b.WriteString("RewriteCond " + a + "\n")
		}
		b.WriteString("RewriteRule .* " + c.At + to + "%{REQUEST_URI} [L]\n")
	}
	for _, k := range pictureKinds {
		rule(k, "%{HTTP:CF-Ray} ^$", "%{HTTP_ACCEPT} image/"+k, c.To+"/"+k+"%{REQUEST_URI} -f")
	}
	// The original, with the word that says it could have been another one.
	rule("plain", c.To+"/webp%{REQUEST_URI} -f")
	return b.String()
}

// LsFolders are the addresses behind the rules: name, folder and the kind of its files.
func (c *copies) LsFolders() [][3]string {
	if c == nil {
		return nil
	}
	return [][3]string{{"avif", c.To + "/avif/", "image/avif jpg, image/avif jpeg, image/avif png"}, {"webp", c.To + "/webp/", "image/webp jpg, image/webp jpeg, image/webp png"}, {"plain", c.Root + "/", ""}}
}
