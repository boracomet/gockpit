package panel

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// container is what the form for a new site says about its image.
func (in NewSite) container() core.Container {
	return core.Container{Image: in.Image, Inside: in.Inside, Mounts: in.Mounts, Data: in.Data, User: in.Login, Password: in.Secret, Beside: in.beside, Name: in.called}
}

// The password for a registry lies locked beside the site and never in its settings, so no page and no answer shows it.

func registryKey(site int64) string { return "registry:" + strconv.FormatInt(site, 10) }

// scopeRegistry has the name of the registry in it: whoever writes another registry into the settings cannot send the
// password there.
func scopeRegistry(s *core.Site) string {
	return registryKey(s.ID) + ":" + s.Container.Registry() + ":" + s.Container.User
}

func (p *Panel) registryPassword(ctx context.Context, s *core.Site) string {
	if s.Kind != core.KindContainer || s.Container.User == "" {
		return ""
	}
	if s.Container.Password != "" {
		return s.Container.Password
	}
	raw := p.Setting(ctx, registryKey(s.ID))
	if raw == "" {
		return ""
	}
	plain, _ := p.Box.Open(scopeRegistry(s), raw)
	return plain
}

var errRegistry = core.Bad("registry_password", core.T("Write the password for this registry too. Many call it a token.", "Bu kayıt sunucusunun parolasını da yazın. Çoğu buna token der."))

// sendSite sends the settings of a site to its server and keeps a new password for a registry once it has worked.
func (p *Panel) sendSite(ctx context.Context, server int64, s *core.Site, log func(string)) error {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return err
	}
	fresh := s.Container.Password
	out := *s
	out.Container.Password = p.registryPassword(ctx, s)
	if err := c.Call(ctx, "site.apply", out, nil, log); err != nil {
		return err
	}
	s.Container.Password = ""
	switch {
	case s.Kind != core.KindContainer || s.Container.User == "":
		return p.forgetRegistry(ctx, s.ID)
	case fresh != "":
		return p.SetSetting(ctx, registryKey(s.ID), p.Box.Seal(scopeRegistry(s), fresh))
	}
	return nil
}

func (p *Panel) forgetRegistry(ctx context.Context, site int64) error {
	_, err := p.DB.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, registryKey(site))
	return err
}

// crateChanged tells whether a container has to be made anew. That can take a while, so it is not done while somebody waits.
func crateChanged(s, old *core.Site) bool {
	if s.Kind != core.KindContainer {
		return false
	}
	look := func(s *core.Site) string {
		b, _ := json.Marshal([]any{s.Container, s.App})
		return string(b)
	}
	return look(s) != look(old)
}

// RenewImage moves a site to the newest version its image leads to, or back to the one from before.
func (p *Panel) RenewImage(ctx context.Context, u *User, id int64, back bool) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	if s.Kind != core.KindContainer {
		return 0, core.Conflict(core.T("This site has no container.", "Bu sitenin kapsayıcısı yok."))
	}
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return 0, err
	}
	if err := p.Away(ctx, s.User); err != nil {
		return 0, err
	}
	title, what := core.Tf("Look for a newer version of %s", "%s için yeni sürüm aranıyor", s.Title()), "site.image"
	if back {
		title, what = core.Tf("Bring back the version before of %s", "%s önceki sürüme dönüyor", s.Title()), "site.image.back"
	}
	p.Audit(ctx, u, what, s.Domain+" "+s.Container.Image)
	return p.Start(ctx, u, title, siteLink(id), func(ctx context.Context, log func(string)) error {
		done, err := p.writing(ctx, s.User)
		if err != nil {
			return err
		}
		defer done()
		var now core.Running
		if err := c.Call(ctx, "site.image", map[string]any{"id": id, "back": back, "password": p.registryPassword(ctx, &s.Site)}, &now, log); err != nil {
			return err
		}
		p.stale(s)
		log(now.Image + " " + core.Short(now.Digest))
		return nil
	})
}

// backRegistry puts the password for a registry back that came with a backup. That of another panel cannot be opened here.
func (p *Panel) backRegistry(ctx context.Context, b *back, s *core.ParcelSite, id int64) error {
	if s.Kind != core.KindContainer || s.Container.User == "" || s.Login == "" {
		return nil
	}
	plain, err := p.Box.Open(scopeRegistry(&s.Site), s.Login)
	if err != nil {
		b.log("! " + s.Domain + ": " + core.Tf("The password for %s does not come back. Write it into the settings of the site.", "%s parolası geri gelmiyor. Sitenin ayarlarına yeniden yazın.", s.Container.Registry()).In(b.u.Locale))
		return nil
	}
	here := s.Site
	here.ID = id
	return p.SetSetting(ctx, registryKey(id), p.Box.Seal(scopeRegistry(&here), plain))
}

// withoutImage goes on with a restore when the image does not come: the site is switched off and its files come back.
// Whoever switches it on fetches the image.
func (p *Panel) withoutImage(ctx context.Context, b *back, s *Site, why error) error {
	s.App.Stopped = true
	if err := store.Tx(ctx, p.DB, func(tx *sql.Tx) error { return keepSpec(ctx, tx, &s.Site) }); err != nil {
		return err
	}
	if err := p.sendSite(ctx, s.Server, &s.Site, b.log); err != nil {
		return err
	}
	b.bad++
	b.off = append(b.off, s.ID)
	b.log("! " + s.Domain + ": " + core.AsError(why).Msg.In(b.u.Locale) + " " + core.T("The site is switched off for now. Switch it on to try again.", "Site şimdilik kapalı. Yeniden denemek için açın.").In(b.u.Locale))
	return nil
}

// backImages brings containers back to the version of their image from the backup when only files come back, because that
// one knows the files. Without it the site goes on with the version it has.
func (p *Panel) backImages(ctx context.Context, b *back, sites []core.ParcelSite) {
	for _, old := range sites {
		id := b.ids[old.ID]
		if old.Kind != core.KindContainer || id == 0 {
			continue
		}
		s, err := scanSite(p.DB.QueryRowContext(ctx, `SELECT `+siteCols+` WHERE s.id = ?`, id).Scan)
		if err == nil && s.Kind != core.KindContainer {
			continue
		}
		if err == nil {
			err = b.call(ctx, "vault.meta", map[string]any{"account": b.t.Account, "images": map[string]int64{itoa(old.ID): id}})
		}
		if err == nil {
			s.Suspended, s.Over = b.t.Suspended || b.t.Over, b.t.Over && !b.t.Suspended
			err = p.sendSite(ctx, s.Server, &s.Site, b.log)
		}
		b.step(ctx, old.Domain, err)
	}
}
