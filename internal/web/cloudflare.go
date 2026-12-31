package web

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/cloudflare"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// keepFor says how long a browser keeps a file.
func keepFor(seconds int) core.Text {
	switch seconds {
	case 0:
		return core.T("As the site says", "Sitenin dediği kadar")
	case 14400:
		return core.T("4 hours", "4 saat")
	case 86400:
		return core.T("1 day", "1 gün")
	case 604800:
		return core.T("1 week", "1 hafta")
	case 2592000:
		return core.T("1 month", "1 ay")
	}
	return core.T("1 year", "1 yıl")
}

func (s *Server) cloudflare() {
	type on struct {
		On bool `json:"on"`
	}
	s.get(anyone, "/cloudflare", "cloudflare", func(r *req) (any, error) {
		ctx := r.Request.Context()
		c, err := r.P.Cloud(ctx, r.U)
		if err != nil {
			return nil, err
		}
		out := gin.H{"cloud": c, "zones": []cloudflare.Zone{}}
		if c.On {
			// The page is there even when Cloudflare is not, so that a new token can be entered.
			if z, err := r.P.CloudZones(ctx, r.U); err == nil {
				out["zones"] = z
			} else {
				out["trouble"] = core.AsError(err).Msg
			}
		}
		return out, nil
	})
	s.do(anyone, "/cloudflare", func(r *req) (*Done, error) {
		var in struct {
			Token string `json:"token"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Your account is linked.", "Hesabınız bağlandı.").to("/cloudflare"), r.P.LinkCloud(r.Request.Context(), r.U, in.Token)
	})
	s.do(anyone, "/cloudflare/settings", func(r *req) (*Done, error) {
		c, err := r.P.Cloud(r.Request.Context(), r.U)
		if err != nil {
			return nil, err
		}
		in := struct {
			Auto   bool `json:"auto"`
			Orange bool `json:"orange"`
		}{c.Auto, c.Orange}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetCloud(r.Request.Context(), r.U, in.Auto, in.Orange)
	})
	s.do(anyone, "/cloudflare/remove", func(r *req) (*Done, error) {
		return said("The account is unlinked. What stands at Cloudflare stays there.", "Hesap ayrıldı. Cloudflare'dekiler orada kalır.").to("/cloudflare"), r.P.UnlinkCloud(r.Request.Context(), r.U)
	})
	s.get(anyone, "/cloudflare/:zone", "cloudflare-zone", func(r *req) (any, error) {
		z, err := r.P.CloudZone(r.Request.Context(), r.U, r.Param("zone"))
		return gin.H{"zone": z, "types": panel.CloudTypes}, err
	})
	s.do(anyone, "/cloudflare/:zone/records", func(r *req) (*Done, error) {
		var in panel.CloudRecord
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SaveCloudRecord(r.Request.Context(), r.U, r.Param("zone"), in)
	})
	s.do(anyone, "/cloudflare/:zone/records/:record/remove", func(r *req) (*Done, error) {
		return said("The record is gone.", "Kayıt silindi."), r.P.RemoveCloudRecord(r.Request.Context(), r.U, r.Param("zone"), r.Param("record"))
	})
	s.do(anyone, "/cloudflare/:zone/records/:record/orange", func(r *req) (*Done, error) {
		var in on
		if err := r.read(&in); err != nil {
			return nil, err
		}
		d := said("Visitors go straight to the server now.", "Ziyaretçiler artık doğrudan sunucuya gidiyor.")
		if in.On {
			d = said("Visitors go through Cloudflare now.", "Ziyaretçiler artık Cloudflare üzerinden geliyor.")
		}
		return d, r.P.OrangeRecord(r.Request.Context(), r.U, r.Param("zone"), r.Param("record"), in.On)
	})
	s.do(anyone, "/cloudflare/:zone/set/:what", func(r *req) (*Done, error) {
		var in struct {
			Value string `json:"value"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetCloudZone(r.Request.Context(), r.U, r.Param("zone"), r.Param("what"), in.Value)
	})
	s.do(anyone, "/cloudflare/:zone/purge", func(r *req) (*Done, error) {
		var in struct {
			Files []string `json:"files"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Cloudflare forgets its copies. This takes a few seconds.", "Cloudflare kopyalarını siliyor. Birkaç saniye sürer."), r.P.PurgeCloud(r.Request.Context(), r.U, r.Param("zone"), in.Files)
	})
	s.do(anyone, "/cloudflare/:zone/origins", func(r *req) (*Done, error) {
		in := struct {
			Pool   string `json:"pool"`
			Name   string `json:"name"`
			On     bool   `json:"on"`
			Weight int    `json:"weight"` // percent
		}{Weight: 100}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.ChangeCloudOrigin(r.Request.Context(), r.U, r.Param("zone"), in.Pool, in.Name, in.On, float64(in.Weight)/100)
	})
	s.do(anyone, "/cloudflare/:zone/balancers/:balancer", func(r *req) (*Done, error) {
		var in on
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SwitchCloudBalancer(r.Request.Context(), r.U, r.Param("zone"), r.Param("balancer"), in.On)
	})

	s.get(anyone, "/sites/:id/cloudflare", "site-cloudflare", func(r *req) (any, error) {
		x, err := r.P.Site(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "cloudflare", r.P.CloudSite(r.Request.Context(), r.U, &x))
	})
	s.do(anyone, "/sites/:id/cloudflare", func(r *req) (*Done, error) {
		task, err := r.P.SetSiteCloud(r.Request.Context(), r.U, r.id(), func(in *panel.CloudSwitches) error { return r.read(in) })
		return said("Saved.", "Kaydedildi.").task(task), err
	})
	s.do(anyone, "/sites/:id/cloudflare/point", func(r *req) (*Done, error) {
		task, err := r.P.PointSite(r.Request.Context(), r.U, r.id())
		return said("The names are led here.", "Adlar buraya yönlendiriliyor.").task(task), err
	})
	s.do(anyone, "/sites/:id/test", func(r *req) (*Done, error) {
		in := struct {
			Minutes int `json:"minutes"`
		}{60}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		task, err := r.P.TestAddress(r.Request.Context(), r.U, r.id(), in.Minutes)
		return said("The address is on its way.", "Adres yolda.").task(task), err
	})
	s.do(anyone, "/sites/:id/test/end", func(r *req) (*Done, error) {
		return said("The test address is gone.", "Test adresi kapandı."), r.P.Ask(r.Request.Context(), r.U, r.id(), "tunnel.end", nil, nil)
	})
}

// shortName is a name inside a zone, as people write it.
func shortName(name, zone string) string {
	if name == zone {
		return "@"
	}
	return strings.TrimSuffix(name, "."+zone)
}
