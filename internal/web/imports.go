package web

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// Accounts and websites that come in from another panel.
func (s *Server) imports() {
	s.get(anyone, "/import", "import", func(r *req) (any, error) {
		ctx := r.Request.Context()
		t, err := r.P.Person(ctx, r.U, r.user())
		if err != nil {
			return nil, err
		}
		out := gin.H{"person": t}
		if out["import"], err = r.P.ImportOf(ctx, r.U, t.ID); err != nil {
			return nil, err
		}
		if out["all"], err = r.P.Imports(ctx, r.U); err != nil {
			return nil, err
		}
		if r.U.Staff() {
			out["people"], err = r.P.People(ctx, r.U, "")
		}
		return out, err
	})
	put := func(path, en, tr string, f func(r *req) (int64, error)) {
		s.router.PUT(path, s.in(anyone, func(r *req) error {
			id, err := f(r)
			if err != nil {
				return err
			}
			r.JSON(http.StatusOK, Done{OK: true, Message: core.T(en, tr).In(r.U.Locale), Task: id})
			return nil
		}))
	}
	put("/import/file", "The archive is here and is being read.", "Arşiv geldi, okunuyor.", func(r *req) (int64, error) {
		return r.P.ImportUpload(r.Request.Context(), r.U, r.user(), r.Query("name"), r.Query("domain"), r.Request.Body)
	})
	put("/import/dump", "The database was added.", "Veritabanı eklendi.", func(r *req) (int64, error) {
		return 0, r.P.ImportDump(r.Request.Context(), r.U, r.user(), r.Request.Body)
	})
	s.do(anyone, "/import/fetch", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
			panel.ImportFrom
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.ImportFetch(r.Request.Context(), r.U, in.User, in.ImportFrom)
		return said("The files are being fetched.", "Dosyalar alınıyor.").task(id), err
	})
	s.do(anyone, "/import/again", func(r *req) (*Done, error) {
		var in struct {
			User   int64  `json:"user"`
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.ImportAgain(r.Request.Context(), r.U, in.User, in.Domain)
		return said("The archive is being read.", "Arşiv okunuyor.").task(id), err
	})
	s.do(anyone, "/import/start", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
			panel.Pick
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.ImportStart(r.Request.Context(), r.U, in.User, in.Pick)
		return said("It is coming over.", "Aktarılıyor.").task(id), err
	})
	s.do(anyone, "/import/drop", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Done.", "Tamam."), r.P.DropImport(r.Request.Context(), r.U, in.User)
	})
}
