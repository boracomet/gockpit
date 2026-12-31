package panel

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// Taking over the sites of a server that runs nginx or Apache without a panel. First comes a look that changes nothing. The
// chosen sites are then made like every other site, with everything the old settings say.

// OldAsk says where the old settings are. Without anything it is the archive the person uploaded last.
type OldAsk struct {
	Here   bool   `json:"here"`   // the nginx or Apache of the server itself
	Path   string `json:"path"`   // a folder or archive on the server
	Text   string `json:"text"`   // the settings themselves
	Server int64  `json:"server"` // of the first two; the server of the person when it is 0
}

// OldTake says which sites are taken over, and for whom.
type OldTake struct {
	OldAsk
	User  int64    `json:"user"`
	Sites []string `json:"sites"`
	Files bool     `json:"files"` // with their files, when they are on the same server
}

// The archive somebody uploaded waits for a day, so that they can look at it and then choose.
const oldStays = 24 * time.Hour

func (p *Panel) oldFile(u *User) string {
	return filepath.Join(p.Dir, "takeover", strconv.FormatInt(u.ID, 10))
}

// OldKeep keeps the settings somebody uploaded, when there is a site in them.
func (p *Panel) OldKeep(u *User, raw []byte) error {
	o, err := p.oldRead(raw)
	if err != nil {
		return err
	}
	if len(o.Sites) == 0 {
		return errNoOld
	}
	dir := filepath.Join(p.Dir, "takeover")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(p.oldFile(u), raw, 0o600)
}

// oldSweep removes what nobody came back for.
func (p *Panel) oldSweep() {
	dir := filepath.Join(p.Dir, "takeover")
	all, _ := os.ReadDir(dir)
	for _, f := range all {
		if st, err := f.Info(); err == nil && p.Now().Sub(st.ModTime()) > oldStays {
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}

var errNoOld = core.Bad("file", core.T("There is no website in it. The settings of nginx have “server { … }” in them, those of Apache “<VirtualHost …>”.", "İçinde web sitesi yok. nginx ayarlarında “server { … }”, Apache ayarlarında “<VirtualHost …>” bulunur."))

// OldDrop forgets the uploaded settings.
func (p *Panel) OldDrop(u *User) error {
	if err := os.Remove(p.oldFile(u)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// oldRead takes one archive at a time, so that many of them cannot fill the memory.
func (p *Panel) oldRead(raw []byte) (*core.Old, error) {
	p.reading.Lock()
	defer p.reading.Unlock()
	b, err := core.OpenBundle(raw)
	if err != nil {
		return nil, err
	}
	return b.ReadOld(), nil
}

// OldLook says what is in the settings and what would become of it. It returns nil when there is nothing to look at.
func (p *Panel) OldLook(ctx context.Context, u *User, in OldAsk) (*core.Old, error) {
	var o *core.Old
	switch {
	case in.Here || in.Path != "":
		// Only whoever owns the server may read files of it.
		if u.Role != Admin {
			return nil, core.ErrDenied
		}
		c, err := p.Engine(ctx, cmp.Or(in.Server, u.Server))
		if err != nil {
			return nil, err
		}
		if in.Here {
			in.Path = ""
		}
		o = &core.Old{}
		if err := c.Call(ctx, "old.look", map[string]any{"path": in.Path}, o, nil); err != nil {
			return nil, err
		}
	case strings.TrimSpace(in.Text) != "":
		var err error
		if o, err = p.oldRead([]byte(in.Text)); err != nil {
			return nil, err
		}
	default:
		st, err := os.Stat(p.oldFile(u))
		if err != nil || p.Now().Sub(st.ModTime()) > oldStays {
			return nil, nil
		}
		raw, err := os.ReadFile(p.oldFile(u))
		if err != nil {
			return nil, err
		}
		if o, err = p.oldRead(raw); err != nil {
			return nil, err
		}
	}
	if u.Role != Admin {
		o.Bare()
	}
	for i := range o.Sites {
		s := &o.Sites[i]
		for _, n := range s.Site.Names() {
			var id int64
			if err := p.DB.QueryRowContext(ctx, `SELECT site FROM names WHERE name = ?`, n).Scan(&id); err == nil && s.Why == (core.Text{}) {
				s.Why = core.Tf("%s already belongs to a site on this panel.", "%s bu paneldeki bir siteye ait.", core.ShowDomain(n))
			}
		}
	}
	return o, nil
}

// OldTake makes the chosen sites. Every one is made like a new site; one that fails does not stop the others.
func (p *Panel) OldTake(ctx context.Context, u *User, in OldTake) (int64, error) {
	t, err := p.Person(ctx, u, in.User)
	if err != nil {
		return 0, err
	}
	here := in.Here || in.Path != ""
	away := in.Files && here && cmp.Or(in.Server, u.Server) != t.Server
	o, err := p.OldLook(ctx, u, in.OldAsk)
	if err != nil {
		return 0, err
	}
	if o == nil {
		return 0, errNoOld
	}
	all := []core.OldSite{}
	for _, d := range in.Sites {
		d = strings.ToLower(strings.TrimSpace(d))
		i := slices.IndexFunc(o.Sites, func(s core.OldSite) bool {
			return s.Site.Domain != "" && (s.Site.Domain == d || core.ShowDomain(s.Site.Domain) == d) && (s.Why == core.Text{})
		})
		if i < 0 {
			for _, s := range o.Sites {
				if s.Site.Domain == d {
					return 0, core.Conflict(s.Why)
				}
			}
			return 0, core.Bad("sites", core.Tf("%s is not in these settings.", "%s bu ayarlarda yok.", d))
		}
		if !slices.ContainsFunc(all, func(s core.OldSite) bool { return s.Site.Domain == o.Sites[i].Site.Domain }) {
			all = append(all, o.Sites[i])
		}
	}
	if len(all) == 0 {
		return 0, core.Bad("sites", core.T("Choose at least one site.", "En az bir site seçin."))
	}
	have, err := p.programs(ctx, t.Server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "takeover", strings.Join(in.Sites, ", "))
	return p.Start(ctx, u, core.Tf("Take over %d sites", "%d site aktarılıyor", len(all)), "/sites", func(ctx context.Context, log func(string)) error {
		if away {
			log(core.T("The account lives on another server, so the files are not copied.", "Hesap başka bir sunucuda, bu yüzden dosyalar kopyalanmaz.").In(u.Locale))
		}
		var bad []string
		for _, s := range all {
			log("› " + core.ShowDomain(s.Site.Domain))
			if err := p.takeOne(ctx, u, t.ID, &s, here && in.Files && !away, have, log); err != nil {
				log(core.AsError(err).Msg.In(u.Locale))
				bad = append(bad, core.ShowDomain(s.Site.Domain))
			}
		}
		if len(bad) > 0 {
			return core.Conflict(core.Tf("These sites are not complete, the reason stands above: %s.", "Şu siteler tamamlanamadı, nedeni yukarıda: %s.", strings.Join(bad, ", ")))
		}
		return nil
	})
}

func (p *Panel) takeOne(ctx context.Context, u *User, user int64, s *core.OldSite, files bool, have []engine.Software, log func(string)) error {
	in := NewSite{User: user, Domain: s.Site.Domain, Kind: s.Site.Kind, Proxy: s.Site.Proxy, old: s, copy: files && (s.Copy != "" || len(s.Beside) > 0)}
	switch s.Site.Kind {
	case core.KindPHP, core.KindNode, core.KindPython:
		in.Version = versionNear(have, string(s.Site.Kind), s.Site.PHP.Version)
		if in.Version == "" {
			return core.Conflict(core.T("The program for this site is not available on this server.", "Bu sitenin programı bu sunucuda bulunmuyor."))
		}
		if v := s.Site.PHP.Version; v != "" && v != in.Version {
			log(core.Tf("PHP %s is not available here. The site gets %s.", "PHP %s burada yok. Site %s ile çalışacak.", v, in.Version).In(u.Locale))
		}
	}
	_, work, err := p.newSite(ctx, u, in)
	if err != nil {
		return err
	}
	return work(ctx, log)
}

// programs are the versions of PHP, Node.js and Python a server has or can install.
func (p *Panel) programs(ctx context.Context, server int64) ([]engine.Software, error) {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return nil, err
	}
	var out []engine.Software
	err = c.Call(ctx, "software.list", struct{}{}, &out, nil)
	return slices.DeleteFunc(out, func(s engine.Software) bool { return s.Missing }), err
}

// versionNear chooses the version a site had, or the next newer one. Without a wish it is the newest one that is there.
func versionNear(have []engine.Software, group, want string) string {
	key := func(v string) int {
		a, b, _ := strings.Cut(v, ".")
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)
		return x*1000 + y
	}
	var all, there []string
	for _, s := range have {
		if v, ok := strings.CutPrefix(s.Name, group+"-"); ok && s.Group == group && core.VersionNumber(v) == nil {
			all = append(all, v)
			if s.Installed {
				there = append(there, v)
			}
		}
	}
	slices.SortFunc(all, func(a, b string) int { return key(a) - key(b) })
	slices.SortFunc(there, func(a, b string) int { return key(a) - key(b) })
	if want != "" {
		for _, v := range all {
			if key(v) >= key(want) {
				return v
			}
		}
	}
	if len(there) > 0 {
		return there[len(there)-1]
	}
	if len(all) > 0 {
		return all[len(all)-1]
	}
	return ""
}

// copyOld brings the files of a site from their old folder on the same server, and reads its .htaccess file afterwards.
func (p *Panel) copyOld(ctx context.Context, u, t *User, s *Site, o *core.OldSite, log func(string)) error {
	most, err := p.spare(ctx, t)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	var k engine.Copied
	if err := c.Call(ctx, "old.copy", map[string]any{"id": s.ID, "folder": o.Folder, "copy": o.Copy, "beside": o.Beside, "most": most}, &k, log); err != nil {
		return err
	}
	log(core.Tf("%d files copied. The old ones stay where they are.", "%d dosya kopyalandı. Eskileri yerinde duruyor.", k.Files).In(u.Locale))
	if k.Links > 0 {
		log(core.Tf("%d links lead out of the folder and were not copied.", "%d bağlantı klasörün dışına çıkıyor, kopyalanmadı.", k.Links).In(u.Locale))
	}
	if k.Closed > 0 {
		log(core.Tf("%d files also belong to something else on the server and were not copied.", "%d dosya sunucudaki başka bir şeye de ait, kopyalanmadı.", k.Closed).In(u.Locale))
	}
	p.stale(*s)
	return c.Call(ctx, "site.apply", s.Site, nil, log)
}
