package web

import (
	"cmp"
	"context"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The page about the people who work in an account with a sign-in of their own.

// mateRow is somebody of a team, with what they may do in words.
type mateRow struct {
	panel.Mate
	What  core.Text `json:"what"`
	Where []string  `json:"websites,omitempty"` // names of the only websites they see
}

func whatOf(r panel.Rights) core.Text {
	x := r.Title()
	if r.Role == panel.RoleOwn {
		x = core.Text{}
		for _, p := range panel.Parts {
			if slices.Contains(r.Parts, p.Key) {
				x.EN, x.TR = x.EN+", "+p.Title.EN, x.TR+", "+p.Title.TR
			}
		}
		x.EN, x.TR = x.EN[min(2, len(x.EN)):], x.TR[min(2, len(x.TR)):]
	}
	if r.Look {
		x.EN, x.TR = x.EN+" · only looking", x.TR+" · yalnızca bakma"
	}
	return x
}

// team lists the people in the account of somebody.
func (r *req) team(ctx context.Context, id int64, sites []panel.Site) ([]mateRow, error) {
	all, err := r.P.Team(ctx, r.U, id)
	out := make([]mateRow, 0, len(all))
	for _, m := range all {
		x := mateRow{Mate: m, What: whatOf(m.Rights)}
		if m.Rights.Only {
			for _, s := range sites {
				if slices.Contains(m.Rights.Sites, s.ID) {
					x.Where = append(x.Where, s.Domain)
				}
			}
		}
		out = append(out, x)
	}
	return out, err
}

// teamForm is what a form about somebody can send. Programs may name websites instead of numbering them.
type teamForm struct {
	panel.SaveMate
	Websites *[]string `json:"websites"`
}

func (r *req) readMate(in *teamForm) error {
	if err := r.read(in); err != nil || in.Websites == nil {
		return err
	}
	in.Only, in.Sites = len(*in.Websites) > 0, nil
	all, err := r.sites(r.U.ID)
	if err != nil {
		return err
	}
	for _, name := range *in.Websites {
		d, err := core.Domain("sites", name)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(s panel.Site) bool { return s.Domain == d })
		if i < 0 {
			return core.Bad("sites", core.Tf("There is no website %s in this account.", "Bu hesapta %s diye bir site yok.", core.ShowDomain(d)))
		}
		in.Sites = append(in.Sites, all[i].ID)
	}
	return nil
}

func (s *Server) team() {
	page := func(r *req) (gin.H, []mateRow, error) {
		ctx := r.Request.Context()
		sites, err := r.sites(r.U.ID)
		if err != nil {
			return nil, nil, err
		}
		people, err := r.team(ctx, r.U.ID, sites)
		names := []gin.H{}
		for _, x := range sites {
			names = append(names, gin.H{"id": x.ID, "domain": x.Domain})
		}
		// Only the person themself lets others in: not a program, and nobody who opened the account as theirs.
		return gin.H{"roles": panel.RolesFor(r.U), "parts": panel.PartsFor(r.U), "sites": names, "post": r.P.CanPost(ctx), "mine": r.U.By == nil && r.U.Via == ""}, people, err
	}
	s.get("", "/team", "team", func(r *req) (any, error) {
		out, people, err := page(r)
		if err != nil {
			return nil, err
		}
		out["people"] = people
		return out, nil
	})
	s.get("", "/team/:id", "mate", func(r *req) (any, error) {
		out, people, err := page(r)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(people, func(m mateRow) bool { return m.ID == r.id() })
		if i < 0 {
			return nil, core.ErrNotFound
		}
		out["person"] = people[i]
		return out, nil
	})
	s.do("", "/team", func(r *req) (*Done, error) {
		var in teamForm
		if err := r.readMate(&in); err != nil {
			return nil, err
		}
		in.ID = 0
		if in.Password == "" {
			in.Password = core.Password()
		}
		m, err := r.P.SaveMate(r.Request.Context(), r.U, in.SaveMate)
		if err != nil {
			return nil, err
		}
		if in.Invite {
			return said("Added. A letter with a link for the password is on its way.", "Eklendi. Parola bağlantısı olan ileti yola çıktı.").with(gin.H{"id": m.ID}), nil
		}
		l := r.U.Locale
		return said("Added. Send these details to the person.", "Eklendi. Bu bilgileri kişiye iletin.").
			secret(core.T("Address", "Adres").In(l), "https://"+s.addressFor(r.Context, &m), core.T("E-mail", "E-posta").In(l), m.Email, core.T("Password", "Parola").In(l), in.Password).
			with(gin.H{"id": m.ID}), nil
	})
	s.do("", "/team/:id", func(r *req) (*Done, error) {
		people, err := r.P.Team(r.Request.Context(), r.U, r.U.ID)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(people, func(m panel.Mate) bool { return m.ID == r.id() })
		if i < 0 {
			return nil, core.ErrNotFound
		}
		m := people[i]
		in := teamForm{SaveMate: panel.SaveMate{Email: m.Email, Name: m.Name, Role: m.Rights.Role, Parts: m.Rights.Parts, Look: m.Rights.Look, Only: m.Rights.Only, Sites: m.Rights.Sites}}
		if err := r.readMate(&in); err != nil {
			return nil, err
		}
		in.ID = m.ID
		_, err = r.P.SaveMate(r.Request.Context(), r.U, in.SaveMate)
		return said("Saved.", "Kaydedildi."), err
	})
	s.do("", "/team/:id/pause", func(r *req) (*Done, error) {
		in := struct {
			On bool `json:"on"`
		}{true}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		d := said("They can sign in again.", "Yeniden giriş yapabilir.")
		if in.On {
			d = said("They cannot sign in until you let them in again.", "Siz yeniden izin verene kadar giriş yapamaz.")
		}
		return d, r.P.PauseMate(r.Request.Context(), r.U, r.id(), in.On)
	})
	s.do("", "/team/:id/invite", func(r *req) (*Done, error) {
		return said("The letter is on its way.", "İleti yola çıktı."), r.P.InviteMate(r.Request.Context(), r.U, r.id())
	})
	s.do("", "/team/:id/remove", func(r *req) (*Done, error) {
		return said("They no longer work here. What they made stays.", "Artık burada çalışmıyor. Yaptıkları kalır.").to("/team"), r.P.RemoveMate(r.Request.Context(), r.U, r.id())
	})
}

// Me is the person who reads the page, also when the page is about the account of somebody else.
func (v *view) Me() *panel.User { return v.In.Self() }

// MyPlace says in a few words who somebody is here.
func (v *view) MyPlace() string {
	me := v.Me()
	if me.Boss == 0 {
		return ""
	}
	x := core.Tf("in the account of %s", "%s hesabında", cmp.Or(v.In.Name, v.In.Email))
	if v.In.ReadOnly {
		x = core.Tf("looks at the account of %s", "%s hesabına bakıyor", cmp.Or(v.In.Name, v.In.Email))
	}
	return x.In(v.Locale)
}
