package web

import (
	"errors"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// mailServer are the pages about the mail of a whole server.
func (s *Server) mailServer() {
	s.get(admin, "/servers/:id/queue", "queue", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		q, err := r.P.MailQueue(r.Request.Context(), x.ID)
		return gin.H{"server": x, "queue": q, "tab": "queue"}, err
	})
	s.do(admin, "/servers/:id/queue/:what", func(r *req) (*Done, error) {
		var in struct {
			ID string `json:"id"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		done := said("The mail server tries again now.", "Posta sunucusu şimdi yeniden deniyor.")
		if r.Param("what") != "send" {
			done = said("Deleted. It will not be sent.", "Silindi. Gönderilmeyecek.")
		}
		return done, r.P.MailQueueDo(r.Request.Context(), r.U, r.id(), r.Param("what"), in.ID)
	})
	s.get(admin, "/servers/:id/mail", "server-mail", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		return gin.H{"server": x, "tab": "mail", "settings": r.P.MailServer(r.Request.Context(), x.ID), "usual": core.MailLimits{Box: core.BoxLimit, Domain: core.DomainLimit, Site: core.SiteLimit, List: core.ListLimit}}, nil
	})
	s.do(admin, "/servers/:id/mail", func(r *req) (*Done, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		now := r.P.MailServer(r.Request.Context(), x.ID)
		in := struct {
			Grey   bool `json:"grey"`
			Lists  bool `json:"lists"`
			Box    int  `json:"box"`
			Domain int  `json:"domain"`
			Site   int  `json:"site"`
			List   int  `json:"list"`
		}{!now.NoGrey, !now.NoLists, now.Limits.Box, now.Limits.Domain, now.Limits.Site, now.Limits.List}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.ChangeMailServer(r.Request.Context(), r.U, x.ID, "mail.switches", "", func(s *panel.MailServer) error {
			s.NoGrey, s.NoLists = !in.Grey, !in.Lists
			s.Limits.Box, s.Limits.Domain, s.Limits.Site, s.Limits.List = in.Box, in.Domain, in.Site, in.List
			return nil
		})
	})
	s.get(admin, "/servers/:id/sending", "sending", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		all, err := r.P.MailSending(r.Request.Context(), x.ID)
		return gin.H{"server": x, "tab": "sending", "senders": all}, err
	})
	s.do(admin, "/servers/:id/sending/release", func(r *req) (*Done, error) {
		var in struct {
			Key string `json:"key"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("It can send again.", "Yeniden gönderebilir."), r.P.MailRelease(r.Request.Context(), r.U, r.id(), in.Key)
	})
	s.do(admin, "/servers/:id/sending/limit", func(r *req) (*Done, error) {
		var in struct {
			Key   string `json:"key"`
			Limit int    `json:"limit"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SenderLimit(r.Request.Context(), r.U, r.id(), in.Key, in.Limit)
	})
	s.get(admin, "/servers/:id/trace", "server-trace", func(r *req) (any, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		return r.trace(gin.H{"server": x, "tab": "trace"}, x.ID, nil)
	})
	s.get(anyone, "/mail/:id/trace", "mail-trace", func(r *req) (any, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return r.trace(gin.H{"domain": d, "tab": "trace"}, d.Server, []string{d.Name})
	})
}

// trace looks for letters when somebody asked for some. What is wrong with the question stands on the page.
func (r *req) trace(out gin.H, server int64, only []string) (any, error) {
	q := panel.Trace{Who: r.Query("who"), Day: r.Query("day")}
	out["q"], out["asked"] = q, r.Request.URL.Query().Has("who")
	if out["asked"] == false {
		return out, nil
	}
	list, err := r.P.MailTrace(r.Request.Context(), server, q, only)
	var bad *core.Error
	if errors.As(err, &bad) && bad.Status < 500 && !wantsJSON(r.Context) {
		out["wrong"] = bad.Msg
		return out, nil
	}
	out["letters"] = list
	return out, err
}
