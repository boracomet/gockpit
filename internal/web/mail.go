package web

import (
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

func (s *Server) mail() {
	s.mailbox()
	s.mailWays()
	s.mailLists()
	s.get(anyone, "/mail", "mail", func(r *req) (any, error) {
		ctx := r.Request.Context()
		all, err := r.P.MailDomains(ctx, r.U)
		if err != nil {
			return nil, err
		}
		sites, err := r.P.Sites(ctx, r.U, 0)
		ready := slices.ContainsFunc(s.versions(ctx, r.U.Server)["mail"], func(x engine.Software) bool { return x.Installed })
		return gin.H{"domains": all, "sites": sites, "ready": ready}, err
	})
	s.do(anyone, "/mail", func(r *req) (*Done, error) {
		var in struct {
			User   int64  `json:"user"`
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.AddMailDomain(r.Request.Context(), r.U, in.User, in.Domain)
		return said("Mail is on for this domain. Add the first mailbox.", "Bu alan adı için e-posta açık. İlk posta kutusunu ekleyin.").to("/mail/" + strconv.FormatInt(id, 10)), err
	})
	s.get(anyone, "/mail/:id", "mail-domain", func(r *req) (any, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		return gin.H{"domain": d, "tab": "", "webmail": r.P.HasWebmail(r.Request.Context(), d.Server), "held": r.P.HeldBoxes(r.Request.Context(), &d)}, err
	})
	s.get(anyone, "/mail/:id/setup", "mail-setup", func(r *req) (any, error) {
		ctx := r.Request.Context()
		d, err := r.P.MailDomain(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		at, err := r.P.MailPlace(ctx, d)
		return gin.H{"domain": d, "tab": "setup", "place": at}, err
	})
	s.get(anyone, "/mail/:id/dns", "mail-dns", func(r *req) (any, error) {
		ctx := r.Request.Context()
		d, err := r.P.MailDomain(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		need, more, err := r.P.MailRecords(ctx, d)
		if err != nil {
			return nil, err
		}
		at, err := r.P.MailPlace(ctx, d)
		out := gin.H{"domain": d, "tab": "dns", "place": at, "records": need, "more": more, "here": r.P.HasZone(ctx, d.Name)}
		if r.Query("look") != "" {
			out["found"], out["found_more"] = r.P.LookMail(ctx, d, need), r.P.LookMail(ctx, d, more)
		}
		return out, err
	})
	s.get(anyone, "/mail/:id/spam", "mail-spam", func(r *req) (any, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		return gin.H{"domain": d, "tab": "spam"}, err
	})
	s.do(anyone, "/mail/:id/spam", func(r *req) (*Done, error) {
		d, err := r.P.MailDomain(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		in := d.Spam
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved. It counts for mail that comes from now on.", "Kaydedildi. Bundan sonra gelen postalar için geçerli."), r.P.DomainSpam(r.Request.Context(), r.U, d.ID, in)
	})
	s.do(anyone, "/mail/:id/certificate", func(r *req) (*Done, error) {
		id, err := r.P.CertifyMail(r.Request.Context(), r.U, r.id())
		return said("The certificate is on its way.", "Sertifika alınıyor.").task(id), err
	})
	s.do(anyone, "/mail/:id/boxes", func(r *req) (*Done, error) {
		var in panel.SaveBox
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SaveMailbox(r.Request.Context(), r.U, r.id(), in)
	})
	s.do(anyone, "/mail/:id/boxes/:box/remove", func(r *req) (*Done, error) {
		return said("The mailbox is gone.", "Posta kutusu silindi.").to("/mail/" + r.Param("id")), r.P.RemoveMailbox(r.Request.Context(), r.U, r.id(), r.num("box"))
	})
	s.do(anyone, "/mail/:id/aliases", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
			To   string `json:"to"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.AddAlias(r.Request.Context(), r.U, r.id(), in.Name, in.To)
	})
	s.do(anyone, "/mail/:id/aliases/:alias/remove", func(r *req) (*Done, error) {
		return said("The forward is gone.", "Yönlendirme silindi."), r.P.RemoveAlias(r.Request.Context(), r.U, r.id(), r.num("alias"))
	})
	s.do(anyone, "/mail/:id/records", func(r *req) (*Done, error) {
		return said("The records are in the DNS now.", "Kayıtlar artık DNS'te."), r.P.MailToZone(r.Request.Context(), r.U, r.id())
	})
	s.do(anyone, "/mail/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Mail is off for this domain.", "Bu alan adı için e-posta kapalı.").to("/mail"), r.P.RemoveMailDomain(r.Request.Context(), r.U, r.id(), in.Confirm)
	})
}
