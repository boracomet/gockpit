package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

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
	s.get(anyone, "/extensions/:id", "extension", func(r *req) (any, error) {
		return r.frame(r.id(), 0)
	})
	s.get(anyone, "/sites/:id/extensions/:extension", "site-extension", func(r *req) (any, error) {
		n, err := strconv.ParseInt(r.Param("extension"), 10, 64)
		if err != nil {
			return nil, core.ErrNotFound
		}
		f, err := r.frame(n, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "extension-"+strconv.FormatInt(n, 10), f)
	})
	// The ticket must not stay anywhere: not in a cache, and not in the address the next page is told about.
	s.router.GET("/extensions/:id/open", s.in(anyone, func(r *req) error {
		site, _ := strconv.ParseInt(r.Query("site"), 10, 64)
		_, to, err := r.P.OpenExtension(r.Request.Context(), r.U, r.id(), site)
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

// extensionFrame is an extension inside a page of the panel.
type extensionFrame struct {
	Extension panel.Extension `json:"extension"`
	URL       string          `json:"url"` // with a ticket, so it is good for a minute
}

// frame lets one address into this page and no other. The frame itself may not lead the panel elsewhere, see the template.
// At the address of the panel it would not be locked in, so that is refused.
func (r *req) frame(id, site int64) (f extensionFrame, err error) {
	if f.Extension, f.URL, err = r.P.OpenExtension(r.Request.Context(), r.U, id, site); err != nil {
		return f, err
	}
	if f.Extension.Place == panel.ExtensionTab {
		return f, core.ErrNotFound
	}
	a, err := url.Parse(f.URL)
	if err != nil {
		return f, err
	}
	here, _, _ := strings.Cut(r.Request.Host, ":")
	if strings.EqualFold(a.Hostname(), here) {
		return f, core.Conflict(core.T("An extension at the address of the panel itself cannot open inside it.", "Panelin kendi adresindeki bir eklenti panelin içinde açılamaz."))
	}
	h := r.Writer.Header()
	h.Set("Content-Security-Policy", h.Get("Content-Security-Policy")+"; frame-src https://"+a.Host)
	h.Set("Cache-Control", "no-store")
	return f, nil
}
