package web

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

type listForm struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Kind    string `json:"kind"` // talk or news
	Owners  string `json:"owners"`
	Writers string `json:"writers"`
	Join    bool   `json:"join"`
	Tag     bool   `json:"tag"`
}

func (f listForm) list() core.MailList {
	return core.MailList{Name: f.Name, Title: f.Title, Talk: f.Kind == "talk", Owners: panel.SplitAddresses(f.Owners), Writers: panel.SplitAddresses(f.Writers), Closed: !f.Join, Tag: f.Tag}
}

func formOf(l core.MailList) listForm {
	f := listForm{Name: l.Name, Title: l.Title, Kind: "news", Owners: strings.Join(l.Owners, "\n"), Writers: strings.Join(l.Writers, "\n"), Join: !l.Closed, Tag: l.Tag}
	if l.Talk {
		f.Kind = "talk"
	}
	return f
}

// mailLists are the pages for letters that go to many.
func (s *Server) mailLists() {
	s.get(anyone, "/mail/:id/lists", "mail-lists", func(r *req) (any, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return gin.H{"domain": d, "tab": "lists", "me": r.U.Email, "new": core.MailList{}}, nil
	})
	s.do(anyone, "/mail/:id/lists", func(r *req) (*Done, error) {
		in := listForm{Join: true}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		l, err := r.P.SaveList(r.Request.Context(), r.U, r.id(), "", in.list())
		if err != nil {
			return nil, err
		}
		return said("The list is ready. Now add people.", "Liste hazır. Şimdi kişileri ekleyin.").to("/mail/" + r.Param("id") + "/lists/" + l.Name), nil
	})
	s.get(anyone, "/mail/:id/lists/:name", "mail-list", func(r *req) (any, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		l, people, err := r.P.ListPeople(r.Request.Context(), r.U, d.ID, r.Param("name"), nil, nil)
		return gin.H{"domain": d, "tab": "lists", "list": l, "people": people}, err
	})
	s.do(anyone, "/mail/:id/lists/:name", func(r *req) (*Done, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		var in listForm
		for _, l := range d.Lists {
			if l.Name == r.Param("name") {
				in = formOf(l)
			}
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		_, err = r.P.SaveList(r.Request.Context(), r.U, d.ID, r.Param("name"), in.list())
		return said("Saved.", "Kaydedildi."), err
	})
	s.do(anyone, "/mail/:id/lists/:name/people", func(r *req) (*Done, error) {
		var in struct {
			Add    string `json:"add"`
			Remove string `json:"remove"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		_, out, err := r.P.ListPeople(r.Request.Context(), r.U, r.id(), r.Param("name"), panel.SplitAddresses(in.Add), panel.SplitAddresses(in.Remove))
		if err != nil {
			return nil, err
		}
		done := said("Saved.", "Kaydedildi.")
		if in.Add != "" {
			done.msg = core.Tf("%d new on the list, %d in all.", "Listeye %d kişi eklendi, toplam %d.", out.Added, len(out.Members))
		} else if out.Removed > 0 {
			done.msg = core.T("Taken off the list.", "Listeden çıkarıldı.")
		}
		return done.with(gin.H{"added": out.Added, "removed": out.Removed, "all": len(out.Members)}), nil
	})
	s.do(anyone, "/mail/:id/lists/:name/remove", func(r *req) (*Done, error) {
		return said("The list is gone.", "Liste silindi.").to("/mail/" + r.Param("id") + "/lists"), r.P.RemoveList(r.Request.Context(), r.U, r.id(), r.Param("name"))
	})
}
