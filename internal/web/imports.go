package web

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// imports are the pages for whoever comes from another panel.
func (s *Server) imports() {
	at := func(id int64) string { return "/imports/" + strconv.FormatInt(id, 10) }
	s.get(staff, "/imports", "imports", func(r *req) (any, error) {
		ctx := r.Request.Context()
		all, err := r.P.Imports(ctx, r.U)
		if err != nil {
			return nil, err
		}
		out := gin.H{"imports": all}
		if r.U.Role == panel.Admin {
			servers, err := r.P.Servers(ctx)
			if err != nil {
				return nil, err
			}
			out["servers"], out["several"] = servers, len(servers) > 1
		}
		return out, nil
	})
	s.do(staff, "/imports", func(r *req) (*Done, error) {
		var in struct {
			Server int64  `json:"server"`
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.NewImport(r.Request.Context(), r.U, in.Server, in.Domain)
		return said("Now send the archive, or say where the files are.", "Şimdi arşivi gönderin ya da dosyaların yerini yazın.").with(gin.H{"id": id}).to(at(id)), err
	})
	s.get(staff, "/imports/:id", "import", func(r *req) (any, error) {
		ctx := r.Request.Context()
		i, err := r.P.Import(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		out := gin.H{"import": i}
		if i.State == "ready" {
			people, err := r.P.People(ctx, r.U, "")
			if err != nil {
				return nil, err
			}
			here := []panel.User{}
			for _, x := range people {
				if x.Server == i.Server && x.Role == panel.Customer {
					here = append(here, x)
				}
			}
			out["people"] = here
			if out["plans"], err = r.P.Plans(ctx, r.U); err != nil {
				return nil, err
			}
		}
		if i.State == "done" {
			out["nameservers"] = r.P.NameServers(ctx)
		}
		return out, nil
	})
	s.router.PUT("/imports/:id/:what", s.in(staff, func(r *req) error {
		ctx, what := r.Request.Context(), r.Param("what")
		if what != "archive" && what != "dump" {
			return core.ErrNotFound
		}
		if err := r.P.SendImport(ctx, r.U, r.id(), what == "dump", r.Request.Body); err != nil {
			return err
		}
		d := Done{OK: true, Message: core.T("The file is here.", "Dosya geldi.").In(r.U.Locale)}
		var err error
		if what == "dump" {
			d.Task, err = r.P.AddDump(ctx, r.U, r.id())
		} else {
			d.Task, err = r.P.LookImport(ctx, r.U, r.id(), r.Query("domain"), nil)
		}
		if err != nil {
			return err
		}
		r.JSON(http.StatusOK, d)
		return nil
	}))
	s.do(staff, "/imports/:id/look", func(r *req) (*Done, error) {
		var in struct {
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		task, err := r.P.LookImport(r.Request.Context(), r.U, r.id(), in.Domain, nil)
		return said("Looking into it.", "İçine bakılıyor.").task(task), err
	})
	s.do(staff, "/imports/:id/fetch", func(r *req) (*Done, error) {
		var in panel.Fetch
		if err := r.read(&in); err != nil {
			return nil, err
		}
		task, err := r.P.LookImport(r.Request.Context(), r.U, r.id(), "", &in)
		return said("The files are being copied.", "Dosyalar kopyalanıyor.").task(task), err
	})
	s.do(staff, "/imports/:id/take", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
			panel.NewPerson
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		made := in.User == 0
		if made && in.Password == "" {
			in.Password = core.Password()
		}
		task, t, err := r.P.TakeImport(r.Request.Context(), r.U, r.id(), in.User, in.NewPerson)
		if err != nil {
			return nil, err
		}
		d := said("Everything is being brought over.", "Her şey taşınıyor.").task(task)
		if made && !in.Invite {
			l := r.U.Locale
			d.secret(core.T("Address", "Adres").In(l), "https://"+s.address(r.Context), core.T("E-mail", "E-posta").In(l), t.Email, core.T("Password", "Parola").In(l), in.Password)
		}
		return d, nil
	})
	s.do(staff, "/imports/:id/remove", func(r *req) (*Done, error) {
		return said("The import is gone.", "İçe aktarma silindi.").to("/imports"), r.P.DropImport(r.Request.Context(), r.U, r.id())
	})
}
