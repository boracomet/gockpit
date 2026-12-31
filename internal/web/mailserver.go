package web

import (
	"github.com/gin-gonic/gin"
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
		return gin.H{"server": x, "tab": "mail", "switches": r.P.MailSwitches(r.Request.Context(), x.ID)}, nil
	})
	s.do(admin, "/servers/:id/mail", func(r *req) (*Done, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		now := r.P.MailSwitches(r.Request.Context(), x.ID)
		in := struct {
			Grey  bool `json:"grey"`
			Lists bool `json:"lists"`
		}{!now.NoGrey, !now.NoLists}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		now.NoGrey, now.NoLists = !in.Grey, !in.Lists
		return said("Saved.", "Kaydedildi."), r.P.SetMailSwitches(r.Request.Context(), r.U, x.ID, now)
	})
}
