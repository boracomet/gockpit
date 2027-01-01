package web

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func (s *Server) extensions() {
	secret := func(r *req, d *Done, v string) *Done {
		return d.to("/extensions").secret(core.T("Secret for checking tickets", "Biletleri denetlemek için gizli anahtar").In(r.U.Locale), v)
	}
	s.get(anyone, "/extensions", "extensions", func(r *req) (any, error) {
		all, err := r.P.Extensions(r.Request.Context(), r.U)
		return gin.H{"extensions": all}, err
	})
	s.do(admin, "/extensions", func(r *req) (*Done, error) {
		in := panel.Extension{Who: panel.Customer}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, key, err := r.P.AddExtension(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		return secret(r, said("Added. It stands in the menu under Extensions.", "Eklendi. Menüde Eklentiler altında duruyor.").with(map[string]int64{"id": id}), key), nil
	})
	s.do(admin, "/extensions/:id", func(r *req) (*Done, error) {
		all, err := r.P.Extensions(r.Request.Context(), r.U)
		if err != nil {
			return nil, err
		}
		var in panel.Extension
		for _, e := range all {
			if e.ID == r.id() {
				in = e
			}
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		in.ID = r.id()
		return said("Saved.", "Kaydedildi.").to("/extensions"), r.P.SetExtension(r.Request.Context(), r.U, in)
	})
	s.do(admin, "/extensions/:id/secret", func(r *req) (*Done, error) {
		key, err := r.P.ExtensionSecret(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return secret(r, said("The old secret does not work any more.", "Eski gizli anahtar artık geçmez."), key), nil
	})
	s.do(admin, "/extensions/:id/remove", func(r *req) (*Done, error) {
		return said("Removed.", "Kaldırıldı.").to("/extensions"), r.P.RemoveExtension(r.Request.Context(), r.U, r.id())
	})
	// The ticket must not stay anywhere: not in a cache, and not in the address the next page is told about.
	s.router.GET("/extensions/:id/open", s.in(anyone, func(r *req) error {
		to, err := r.P.OpenExtension(r.Request.Context(), r.U, r.id())
		if err != nil {
			return err
		}
		r.Header("Cache-Control", "no-store")
		r.Header("Referrer-Policy", "no-referrer")
		if wantsJSON(r.Context) {
			r.JSON(http.StatusOK, gin.H{"url": to})
			return nil
		}
		r.Redirect(http.StatusSeeOther, to)
		return nil
	}))
}
