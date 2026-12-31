package web

import (
	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
)

// mailWays are the pages about the way mail takes, and about mailboxes that come from somewhere else.
func (s *Server) mailWays() {
	s.get(anyone, "/mail/:id/ways", "mail-ways", func(r *req) (any, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return gin.H{"domain": d, "tab": "ways", "over": r.P.MailServer(r.Request.Context(), d.Server).Out.Host}, nil
	})
	s.do(anyone, "/mail/:id/ways", func(r *req) (*Done, error) {
		var in struct {
			Where string `json:"where"`
			Main  string `json:"main"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved. Now look at the records under DNS.", "Kaydedildi. Şimdi DNS bölümündeki kayıtlara bakın."), r.P.DomainWhere(r.Request.Context(), r.U, r.id(), in.Where, in.Main)
	})
	s.do(anyone, "/mail/:id/copy", func(r *req) (*Done, error) {
		var in struct {
			Copy string `json:"copy"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved. It counts for mail from now on.", "Kaydedildi. Bundan sonraki postalar için geçerli."), r.P.DomainCopy(r.Request.Context(), r.U, r.id(), in.Copy)
	})
	out := func(r *req) (in core.MailOut, d *Done, err error) {
		err = r.read(&in)
		if in.Host == "" {
			return in, said("Mail goes straight to its receivers now.", "Postalar artık doğrudan alıcılarına gidiyor."), err
		}
		return in, said("It works. Mail goes over the other server from now on.", "Çalışıyor. Postalar bundan sonra öteki sunucudan gidiyor."), err
	}
	s.do(anyone, "/mail/:id/out", func(r *req) (*Done, error) {
		in, d, err := out(r)
		if err != nil {
			return nil, err
		}
		if !in.Set() && !in.Straight && r.P.MailServer(r.Request.Context(), r.U.Server).Out.Set() {
			d = said("Mail takes the way of the server again.", "Postalar yeniden sunucunun yolundan gidiyor.")
		}
		return d, r.P.DomainOut(r.Request.Context(), r.U, r.id(), in)
	})
	s.do(admin, "/servers/:id/out", func(r *req) (*Done, error) {
		x, err := r.P.Server(r.Request.Context(), r.id())
		if err != nil {
			return nil, err
		}
		in, d, err := out(r)
		if err != nil {
			return nil, err
		}
		return d, r.P.ServerOut(r.Request.Context(), r.U, x.ID, in)
	})
	s.do(anyone, "/mail/:id/import", func(r *req) (*Done, error) {
		var in struct {
			List string `json:"list"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		made, err := r.P.ImportBoxes(r.Request.Context(), r.U, r.id(), in.List)
		if err != nil {
			return nil, err
		}
		d := said("The mailboxes are ready.", "Posta kutuları hazır.").with(made)
		for _, m := range made {
			if m.Password != "" {
				d.secret(m.Address, m.Password)
			}
		}
		return d, nil
	})
	s.do(anyone, "/mail/:id/boxes/:box/fetch", func(r *req) (*Done, error) {
		var in core.MailFetch
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.FetchMail(r.Request.Context(), r.U, r.id(), r.num("box"), in)
		return said("The letters are on their way. This can take a while; you can close the page.", "Postalar geliyor. Biraz sürebilir; sayfayı kapatabilirsiniz.").task(id), err
	})
	s.do(anyone, "/mail/:id/boxes/:box/empty", func(r *req) (*Done, error) {
		in := struct {
			What string `json:"what"`
			Days int    `json:"days"`
		}{}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The letters are gone.", "Postalar silindi."), r.P.EmptyMailbox(r.Request.Context(), r.U, r.id(), r.num("box"), in.What, in.Days)
	})
}
