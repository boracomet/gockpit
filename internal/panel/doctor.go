package panel

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// The engine looks at the machine. The panel adds what only it knows: its own database, the certificates it gets, and
// which sites there should be.

type remedy struct {
	core.Finding
	fix func(ctx context.Context, log func(string)) error
}

// Doctor lists what was looked at on a server, the worst first.
func (p *Panel) Doctor(ctx context.Context, u *User, server int64) ([]core.Finding, error) {
	if u.Role != Admin {
		return nil, core.ErrDenied
	}
	own, theirs, err := p.examine(ctx, server)
	if err != nil {
		return nil, err
	}
	for _, r := range own {
		theirs = append(theirs, r.Finding)
	}
	away := p.aside(ctx, server)
	for i := range theirs {
		theirs[i].Aside = slices.Contains(away, theirs[i].ID)
	}
	return worstFirst(theirs), nil
}

func worstFirst(all []core.Finding) []core.Finding {
	rank := func(f *core.Finding) int {
		switch {
		case f.Aside:
			return 4
		case f.State == core.Sick:
			return 0
		case f.State == core.Fine:
			return 3
		case strings.HasPrefix(f.ID, core.Advice):
			return 2
		}
		return 1
	}
	slices.SortStableFunc(all, func(a, b core.Finding) int { return rank(&a) - rank(&b) })
	return all
}

func (p *Panel) sitesOf(ctx context.Context, server int64) ([]Site, []int64, error) {
	sites, err := store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE s.server = ? ORDER BY s.id`, server)
	ids := []int64{}
	for _, s := range sites {
		ids = append(ids, s.ID)
	}
	if err == nil && server == 1 {
		var posts []Address
		posts, err = p.signposts(ctx)
		for _, a := range posts {
			ids = append(ids, core.Signposts+a.ID)
		}
	}
	return sites, ids, err
}

// signposts are the addresses of resellers that worked at some time, see addresses.go.
func (p *Panel) signposts(ctx context.Context) ([]Address, error) {
	return store.Query(ctx, p.DB, scanAddress, `SELECT `+addressCols+` WHERE a.signpost <> '' ORDER BY a.id`)
}

func (p *Panel) examine(ctx context.Context, server int64) (own []remedy, theirs []core.Finding, err error) {
	sites, ids, err := p.sitesOf(ctx, server)
	if err != nil {
		return nil, nil, err
	}
	if server == 1 {
		own = append(own, p.ownDatabase(ctx))
	}
	c, err := p.Engine(ctx, server)
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		err = c.Call(ctx, "doctor.look", map[string]any{"sites": ids}, &theirs, nil)
		cancel()
	}
	if err != nil {
		return nil, nil, err
	}
	for i := range theirs {
		placed(&theirs[i], server)
	}
	if more := p.advice(ctx, server, sites); len(more) > 0 {
		own = append(own, more...)
		theirs = slices.DeleteFunc(theirs, func(f core.Finding) bool { return f.ID == core.Advice+"none" })
	}
	missing := map[int64]bool{}
	theirs = slices.DeleteFunc(theirs, func(f core.Finding) bool {
		if strings.HasPrefix(f.ID, core.LostSite) {
			missing[f.Site] = true
			return true
		}
		return false
	})
	// A site whose certificate is missing on the server is there already; the reason comes from here.
	for _, s := range sites {
		if missing[s.ID] {
			if !p.beingMade(&s) {
				own = append(own, p.lostAil(&s))
			}
			continue
		}
		if s.CertError != nil && s.Cert == "acme" {
			own = append(own, p.certAil(&s))
		}
	}
	if server != 1 {
		return own, theirs, nil
	}
	posts, err := p.signposts(ctx)
	for _, a := range posts {
		if missing[core.Signposts+a.ID] || a.CertError != nil {
			own = append(own, p.signpostAil(a, missing[core.Signposts+a.ID]))
		}
	}
	return own, theirs, err
}

// beingMade says that a site is so new that its server may not know it yet.
func (p *Panel) beingMade(s *Site) bool { return p.now()-s.Created < 600 }

func (p *Panel) lostAil(s *Site) remedy {
	what := core.T("Sets the site up again as the panel knows it. Files that are there stay as they are.", "Siteyi panelin bildiği gibi yeniden kurar. Var olan dosyalar olduğu gibi kalır.")
	return remedy{core.Finding{ID: core.LostSite + itoa(s.ID), State: core.Sick, Site: s.ID, Title: core.Tf("%s is missing on the server", "%s sunucuda eksik", s.Title()), Fix: &what,
		Why: core.T("The panel knows this site, but its settings are gone on the server, so nobody can open it.", "Panel bu siteyi biliyor ama sunucudaki ayarları kaybolmuş, bu yüzden kimse açamaz.")}, func(ctx context.Context, log func(string)) error {
		if err := p.applyAccount(ctx, s.User, ""); err != nil {
			return err
		}
		t, err := p.user(ctx, p.DB, s.User)
		if err != nil {
			return err
		}
		return p.setUp(ctx, &t, s, log)
	}}
}

// signpostAil is about an address of a reseller: https://name/ leads nowhere, or its certificate cannot be renewed.
func (p *Panel) signpostAil(a Address, gone bool) remedy {
	r := remedy{core.Finding{ID: "address:" + itoa(a.ID), Link: addressLink(a.ID)}, func(ctx context.Context, _ func(string)) error { return p.certifyAddress(ctx, a) }}
	what := core.T("Asks for a new certificate.", "Yeni bir sertifika ister.")
	if gone {
		what = core.T("Sets the way up again.", "Yolu yeniden kurar.")
		r.State, r.Title = core.Sick, core.Tf("%s does not lead to the panel any more", "%s artık panele götürmüyor", a.Title())
		r.Why = core.T("Its settings are gone on the server. Whoever types the name alone does not get to the sign-in page.", "Sunucudaki ayarları kaybolmuş. Yalnızca adı yazan giriş sayfasına ulaşamaz.")
	} else {
		r.State, r.Title, r.Why, r.Alone = core.Warn, core.Tf("The certificate of %s could not be renewed", "%s sertifikası yenilenemedi", a.Title()), *a.CertError, true
	}
	r.Fix = &what
	return r
}

func (p *Panel) certAil(s *Site) remedy {
	r := remedy{Finding: core.Finding{ID: "cert:" + itoa(s.ID), State: core.Warn, Site: s.ID, Title: core.Tf("%s has no certificate that browsers accept", "%s için tarayıcıların kabul ettiği bir sertifika yok", s.Title()), Why: *s.CertError, Link: siteLink(s.ID) + "/ssl", Alone: true}} // the panel tries every day anyway, and mostly the DNS has to change first
	if s.CertUntil > 0 {
		r.Title = core.Tf("The certificate of %s could not be renewed", "%s sertifikası yenilenemedi", s.Title())
	}
	what := core.T("Asks for a new certificate.", "Yeni bir sertifika ister.")
	r.Fix = &what
	r.fix = func(ctx context.Context, log func(string)) error { return p.certify(ctx, s, log) }
	return r
}

// ownDatabase checks what the panel keeps everything in.
func (p *Panel) ownDatabase(ctx context.Context) remedy {
	r := remedy{Finding: core.Finding{ID: "panel:database", State: core.Fine, Title: core.T("The database of the panel is whole", "Panelin veritabanı sağlam")}}
	lines, err := store.Check(ctx, p.DB)
	if err == nil && len(lines) == 0 {
		return r
	}
	if err != nil {
		lines = append(lines, err.Error())
	}
	r.State, r.Title = core.Sick, core.T("The database of the panel is damaged", "Panelin veritabanı hasarlı")
	r.Why = core.T("Entries can be missing. Often a full disk or a hard switch-off is the reason. Put back a copy of the folder of the panel if nothing below helps.", "Kayıtlar eksik olabilir. Çoğu zaman nedeni dolu disk ya da ani kapanmadır. Aşağıdakiler yardımcı olmazsa panel klasörünün bir kopyasını geri koyun.")
	if p.dataPlace != "" {
		r.Why = core.T("The panel keeps its data in PostgreSQL, and that cannot read all of it. Often a full disk or a hard switch-off is the reason. Put back a copy of that database.", "Panel verilerini PostgreSQL'de tutuyor ve PostgreSQL bunların hepsini okuyamıyor. Çoğu zaman nedeni dolu disk ya da ani kapanmadır. O veritabanının bir kopyasını geri koyun.")
	}
	r.Detail = strings.Join(lines, "\n")
	if err == nil && store.OnlyIndexes(lines) {
		what := core.T("Builds the lists for searching anew. The entries themselves are whole and stay as they are.", "Arama listelerini yeniden oluşturur. Kayıtların kendisi sağlamdır ve olduğu gibi kalır.")
		r.Fix = &what
		r.fix = func(ctx context.Context, _ func(string)) error { return store.Reindex(ctx, p.DB) }
	}
	return r
}

// Repair repairs what was chosen, or without a choice everything that may be done together.
func (p *Panel) Repair(ctx context.Context, u *User, server int64, ids []string) (int64, error) {
	if u.Role != Admin {
		return 0, core.ErrDenied
	}
	s, err := p.Server(ctx, server)
	if err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "doctor.fix", strings.TrimSpace(s.Name+" "+strings.Join(ids, " ")))
	return p.Start(ctx, u, core.Tf("Repair %s", "%s onarılıyor", s.Name), "/doctor?server="+itoa(server), func(ctx context.Context, log func(string)) error {
		own, theirs, err := p.examine(ctx, server)
		if err != nil {
			return err
		}
		var bad error
		wants := func(f *core.Finding) bool {
			return f.Fix != nil && (len(ids) == 0 && !f.Alone || slices.Contains(ids, f.ID))
		}
		var there []string // named one by one: nothing that turns up in between is repaired unseen
		for _, f := range theirs {
			if wants(&f) {
				there = append(there, f.ID)
			}
		}
		if len(there) > 0 {
			_, known, err := p.sitesOf(ctx, server)
			if err != nil {
				return err
			}
			bad = c.Call(ctx, "doctor.fix", map[string]any{"sites": known, "ids": there, "locale": u.Locale}, nil, log)
		}
		n := len(there)
		for _, r := range own {
			if !wants(&r.Finding) {
				continue
			}
			n++
			log("› " + r.Title.In(u.Locale))
			log("  " + r.Fix.In(u.Locale))
			if err := r.fix(ctx, log); err != nil {
				log("  ✗ " + core.AsError(err).Msg.In(u.Locale))
				bad = errors.Join(bad, err)
				continue
			}
			log("  ✓")
		}
		if n == 0 {
			log(core.T("There is nothing to repair.", "Onarılacak bir şey yok.").In(u.Locale))
		}
		return notAll(bad)
	})
}

// SiteDoctor is the small version for one site. It says nothing about the server or about others.
func (p *Panel) SiteDoctor(ctx context.Context, u *User, id int64) ([]core.Finding, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return nil, err
	}
	var out []core.Finding
	if err := p.Ask(ctx, u, id, "site.doctor", nil, &out); core.AsError(err).Code == core.ErrNotFound.Code && !p.beingMade(&s) {
		return []core.Finding{p.lostAil(&s).Finding}, nil
	} else if err != nil {
		return nil, err
	}
	t, err := p.user(ctx, p.DB, s.User)
	if err != nil {
		return nil, err
	}
	var disk int64
	if t.Limits.Disk > 0 && p.DB.QueryRowContext(ctx, `SELECT disk FROM usage WHERE user = ?`, t.ID).Scan(&disk) == nil {
		if mb := disk >> 20; mb*100/int64(t.Limits.Disk) >= 95 {
			f := core.Finding{ID: "site:" + itoa(id) + ":disk", State: core.Warn, Site: id, Title: core.Tf("%d of %d MB of the disk space are in use", "%d / %d MB disk alanı kullanılıyor", mb, t.Limits.Disk),
				Why: core.T("When it is used up, uploads, e-mail and databases stop working. Delete what you do not need, or ask for a larger package.", "Dolunca yüklemeler, e-posta ve veritabanları durur. Gerekmeyenleri silin ya da daha büyük bir paket isteyin."), Link: "/account/usage"}
			if mb >= int64(t.Limits.Disk) {
				f.State = core.Sick
			}
			out = append(out, f)
		}
	}
	if s.CertError != nil && s.Cert == "acme" {
		out = append(out, p.certAil(&s).Finding)
	}
	return worstFirst(out), nil
}

func (p *Panel) SiteRepair(ctx context.Context, u *User, id int64, ids []string) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return 0, err
	}
	if err := p.Away(ctx, s.User); err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "site.heal", s.Domain)
	return p.Start(ctx, u, core.Tf("Repair %s", "%s onarılıyor", s.Title()), siteLink(id)+"/watch", func(ctx context.Context, log func(string)) error {
		done, err := p.writing(ctx, s.User)
		if err != nil {
			return err
		}
		defer done()
		if len(ids) == 0 || slices.Contains(ids, core.LostSite+itoa(id)) {
			if err := c.Call(ctx, "site.doctor", map[string]any{"id": id}, nil, nil); core.AsError(err).Code == core.ErrNotFound.Code && !p.beingMade(&s) {
				r := p.lostAil(&s)
				log("› " + r.Title.In(u.Locale))
				log("  " + r.Fix.In(u.Locale))
				return r.fix(ctx, log)
			}
		}
		var bad error
		mine := slices.Contains(ids, "cert:"+itoa(id))
		rest := slices.DeleteFunc(slices.Clone(ids), func(x string) bool { return !strings.HasPrefix(x, "site:"+itoa(id)+":") })
		if len(ids) == 0 || len(rest) > 0 {
			bad = c.Call(ctx, "site.heal", map[string]any{"id": id, "ids": rest, "locale": u.Locale}, nil, log)
		}
		if mine && s.CertError != nil && s.Cert == "acme" {
			log("› " + s.CertError.In(u.Locale))
			if err := p.certify(ctx, &s, log); err != nil {
				log("  ✗ " + core.AsError(err).Msg.In(u.Locale))
				bad = errors.Join(bad, err)
			}
		}
		return notAll(bad)
	})
}

// notAll says in one sentence that something is left. What it was stands in the log.
func notAll(err error) error {
	if err == nil {
		return nil
	}
	return core.Conflict(core.T("Not everything could be repaired. The log shows why.", "Her şey onarılamadı. Nedeni günlükte yazıyor.")).With(err)
}

// Rescues are what the watchdog of a server did, the newest first.
func (p *Panel) Rescues(ctx context.Context, u *User, server int64) ([]engine.Rescue, error) {
	if u.Role != Admin {
		return nil, core.ErrDenied
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return nil, err
	}
	var out []engine.Rescue
	err = c.Call(ctx, "sys.rescues", map[string]int64{"after": 0}, &out, nil)
	slices.Reverse(out)
	return out, err
}

// askWatchdogs tells the administrators what the watchdogs did since the last time.
func (p *Panel) askWatchdogs(ctx context.Context) {
	if !p.asking.TryLock() {
		return
	}
	defer p.asking.Unlock()
	for _, s := range must(p.Servers(ctx)) {
		if !s.Joined {
			continue
		}
		c, err := p.Engine(ctx, s.ID)
		if err != nil {
			continue
		}
		key := "rescues:" + itoa(s.ID)
		last, _ := strconv.ParseInt(p.Setting(ctx, key), 10, 64)
		var list []engine.Rescue
		short, cancel := context.WithTimeout(ctx, 20*time.Second)
		err = c.Call(short, "sys.rescues", map[string]int64{"after": last}, &list, nil)
		cancel()
		if err != nil || len(list) == 0 {
			continue
		}
		if err := p.SetSetting(ctx, key, itoa(list[len(list)-1].N)); err != nil {
			continue
		}
		for _, r := range list {
			if r.At > p.now()-6*3600 { // older ones are no news any more
				p.aboutServer(ctx, rescueReport(&s, &r))
			}
		}
	}
}

func rescueReport(s *Server, r *engine.Rescue) report {
	out := report{topic: "service", state: "warn", server: s.Name, at: r.At, letter: true}
	out.Letter = Letter{Mark: "rescue:" + itoa(s.ID) + ":" + itoa(r.N), Path: "/doctor?server=" + itoa(s.ID), Button: core.T("Open the doctor", "Doktoru aç")}
	switch r.What {
	case "ended":
		out.Subject = core.Tf("%s stopped on %s and runs again", "%s, %s sunucusunda durdu ve yeniden çalışıyor", r.Title, s.Name)
		out.Lines = []core.Text{core.T("It ended with an error. The system started it again within seconds.", "Bir hatayla kapandı. Sistem onu birkaç saniye içinde yeniden başlattı.")}
	case "hung":
		out.Subject = core.Tf("%s did not answer on %s and was restarted", "%s, %s sunucusunda yanıt vermiyordu, yeniden başlatıldı", r.Title, s.Name)
		out.Lines = []core.Text{core.T("It ran, but answered nobody for some minutes.", "Çalışıyordu ama birkaç dakika kimseye yanıt vermedi.")}
	default:
		out.Must = true
		out.Subject = core.Tf("%s does not answer on %s", "%s, %s sunucusunda yanıt vermiyor", r.Title, s.Name)
		out.Lines = []core.Text{core.T("Restarting did not help, so the panel leaves it alone now. Please look at it.", "Yeniden başlatmak yetmedi, bu yüzden panel artık dokunmuyor. Lütfen bir bakın.")}
	}
	return out
}
