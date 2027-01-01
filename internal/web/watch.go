package web

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// Watching sites, where messages go, and the doctor.

type watchPage struct {
	Watch   panel.Watch   `json:"watch"`
	History panel.History `json:"history"`
}

// withWatch adds to a list of sites how each of them is doing.
func withWatch(ctx context.Context, p *panel.Panel, u *panel.User, sites []panel.Site) ([]panel.Site, error) {
	all, err := p.Watches(ctx, u)
	for i := range sites {
		if w, ok := all[sites[i].ID]; ok && w.Every > 0 && w.State != "" {
			sites[i].Watch = &w
		}
	}
	return sites, err
}

func (s *Server) watching() {
	s.get(anyone, "/sites/:id/watch", "site-watch", func(r *req) (any, error) {
		ctx := r.Request.Context()
		w, err := r.P.Watch(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		h, err := r.P.History(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "watch", watchPage{w, h})
	})
	s.do(anyone, "/sites/:id/watch", func(r *req) (*Done, error) {
		w, err := r.P.Watch(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		in := struct {
			Every int    `json:"every"`
			Path  string `json:"path"`
			Word  string `json:"word"`
			Slow  int    `json:"slow"`
		}{w.Every, w.Path, w.Word, w.Slow}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetWatch(r.Request.Context(), r.U, r.id(), func(w *panel.Watch) {
			w.Every, w.Path, w.Word, w.Slow = in.Every, in.Path, in.Word, in.Slow
		})
	})
	s.do(anyone, "/sites/:id/watch/now", func(r *req) (*Done, error) {
		w, err := r.P.LookNow(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		d := said("The site is there.", "Site açılıyor.")
		if w.Misses > 0 {
			why := panel.WhyText(&w)
			d = &Done{msg: why}
		}
		return d.with(w), nil
	})
	s.get(anyone, "/sites/:id/doctor", "site-doctor", func(r *req) (any, error) {
		all, err := r.P.SiteDoctor(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "watch", all)
	})
	type chosen struct {
		IDs []string `json:"ids"`
	}
	s.do(anyone, "/sites/:id/doctor", func(r *req) (*Done, error) {
		var in chosen
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.SiteRepair(r.Request.Context(), r.U, r.id(), in.IDs)
		return said("The repair has begun.", "Onarım başladı.").task(id).to(fmt.Sprintf("/sites/%d/doctor", r.id())), err
	})

	s.get(admin, "/doctor", "doctor", func(r *req) (any, error) {
		ctx := r.Request.Context()
		servers, err := r.P.Servers(ctx)
		if err != nil {
			return nil, err
		}
		out := gin.H{"server": r.server(), "servers": servers}
		all, err := r.P.Doctor(ctx, r.U, r.server())
		if err != nil {
			e := core.AsError(err)
			if e.Status == 404 {
				return nil, err
			}
			out["away"] = e.Msg
			return out, nil
		}
		n, together := 0, 0
		var list, aside []core.Finding
		for _, f := range all {
			if f.Aside {
				aside = append(aside, f)
				continue
			}
			list = append(list, f)
			if f.State != core.Fine {
				n++
				if f.Fix != nil && !f.Alone {
					together++
				}
			}
		}
		out["findings"], out["aside"], out["wrong"], out["together"] = list, aside, n, together
		out["rescues"], _ = r.P.Rescues(ctx, r.U, r.server())
		return out, nil
	})
	s.do(admin, "/doctor", func(r *req) (*Done, error) {
		var in chosen
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.Repair(r.Request.Context(), r.U, r.server(), in.IDs)
		return said("The repair has begun.", "Onarım başladı.").task(id).to(fmt.Sprintf("/doctor?server=%d", r.server())), err
	})

	s.do(admin, "/doctor/aside", func(r *req) (*Done, error) {
		var in struct {
			ID   string `json:"id"`
			Back bool   `json:"back"` // it is wanted again
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		d := said("Put aside. It stands at the end of the page.", "Kenara kondu. Sayfanın sonunda duruyor.")
		if in.Back {
			d = said("It is back in the list.", "Yeniden listede.")
		}
		return d.to(fmt.Sprintf("/doctor?server=%d", r.server())), r.P.SetAside(r.Request.Context(), r.U, r.server(), in.ID, !in.Back)
	})

	s.get(admin, "/servers/:id/load", "server-load", func(r *req) (any, error) {
		ctx := r.Request.Context()
		x, err := r.P.Server(ctx, r.id())
		if err != nil {
			return nil, err
		}
		days, _ := strconv.Atoi(r.Query("days"))
		if days < 1 || days > 400 {
			days = 30
		}
		out := gin.H{"server": x, "days": days, "spans": []int{1, 7, 30, 90, 365}, "levels": r.P.Levels(ctx, x.ID)}
		h, err := r.P.ServerHistory(ctx, r.U, x.ID, days)
		if err != nil {
			out["away"] = core.AsError(err).Msg
		}
		out["history"] = h
		return out, nil
	})
	s.do(admin, "/servers/:id/levels", func(r *req) (*Done, error) {
		in := r.P.Levels(r.Request.Context(), r.id()) // what is left out stays
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetLevels(r.Request.Context(), r.U, r.id(), in)
	})

	s.get(anyone, "/notices", "notices", func(r *req) (any, error) {
		all, err := r.P.Places(r.Request.Context(), r.U)
		return gin.H{"places": all, "topics": panel.TopicsFor(r.U), "mail": r.P.CanPost(r.Request.Context())}, err
	})
	s.do(anyone, "/notices", func(r *req) (*Done, error) {
		var in panel.NewPlace
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, secret, err := r.P.AddPlace(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		d := said("Added. Send a try to see whether it arrives.", "Eklendi. Ulaşıp ulaşmadığını görmek için bir deneme gönderin.").with(map[string]int64{"id": id}).to("/notices")
		if secret != "" {
			d = d.secret(core.T("Secret for checking the signature", "İmzayı denetlemek için gizli anahtar").In(r.U.Locale), secret)
		}
		return d, nil
	})
	s.do(anyone, "/notices/:id", func(r *req) (*Done, error) {
		all, err := r.P.Places(r.Request.Context(), r.U)
		if err != nil {
			return nil, err
		}
		id, in := placeID(r), panel.NewPlace{}
		for _, l := range all {
			if l.ID == id || id == 0 && l.Kind == "mail" {
				in = panel.NewPlace{Name: l.Name, Wants: l.Wants, Others: l.Others}
			}
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi.").to("/notices"), r.P.SetPlace(r.Request.Context(), r.U, id, in)
	})
	s.do(anyone, "/notices/:id/remove", func(r *req) (*Done, error) {
		return said("Removed.", "Kaldırıldı.").to("/notices"), r.P.RemovePlace(r.Request.Context(), r.U, r.id())
	})
	s.do(anyone, "/notices/:id/try", func(r *req) (*Done, error) {
		return said("Sent. It should be there by now.", "Gönderildi. Şimdiye ulaşmış olmalı.").to("/notices"), r.P.TryPlace(r.Request.Context(), r.U, placeID(r))
	})
	s.do(anyone, "/notices/:id/secret", func(r *req) (*Done, error) {
		secret, err := r.P.NewSecret(r.Request.Context(), r.U, r.id())
		return said("The old secret does not work any more.", "Eski gizli anahtar artık geçmez.").to("/notices").secret(core.T("Secret for checking the signature", "İmzayı denetlemek için gizli anahtar").In(r.U.Locale), secret), err
	})
}

// placeID is the number of a place. The e-mail address is called mail and has none; anything else that is no number
// belongs to nobody.
func placeID(r *req) int64 {
	if r.Param("id") == "mail" {
		return 0
	}
	return cmp.Or(r.id(), -1)
}

// upShare writes a share of time. Rounding never makes 100 out of something that was not.
func upShare(p float64, locale string) string {
	if p < 0 {
		return "–"
	}
	s := strconv.FormatFloat(float64(int(min(p, 100)*100))/100, 'f', -1, 64)
	switch locale {
	case "tr":
		return "%" + strings.Replace(s, ".", ",", 1)
	case "de", "es":
		return strings.Replace(s, ".", ",", 1) + " %"
	}
	return s + " %"
}

func whyWatch(w panel.Watch, locale string) string { return panel.WhyText(&w).In(locale) }

func whyOutage(o panel.Outage, locale string) string {
	if o.Why == "word" { // the word may be another one by now
		return core.T("The page did not show the word it should.", "Sayfada olması gereken sözcük yazmıyordu.").In(locale)
	}
	return panel.WhyText(&panel.Watch{Why: o.Why, Code: o.Code}).In(locale)
}

func seconds(ms any, locale string) string {
	n := toFloat(ms)
	if n < 1000 {
		return fmt.Sprintf("%.0f ms", n)
	}
	switch locale {
	case "tr":
		return strings.Replace(fmt.Sprintf("%.1f sn", n/1000), ".", ",", 1)
	case "de", "es":
		return strings.Replace(fmt.Sprintf("%.1f s", n/1000), ".", ",", 1)
	}
	return fmt.Sprintf("%.1f s", n/1000)
}

// hours draws the last day: how long the answers took, and where the site was away. Every hour has its place, also the
// ones in which nobody looked.
func hours(list []panel.Hour, now time.Time, locale string) template.HTML {
	const h, n = 120.0, 24
	at := map[int64]panel.Hour{}
	top := int64(300)
	for _, x := range list {
		at[x.At] = x
		top = max(top, x.MS)
	}
	first := now.Unix()/3600*3600 - (n-1)*3600
	w := 600.0 / n
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="chart bars" viewBox="0 0 600 %g" preserveAspectRatio="none" role="img" aria-label="%s">`, h, core.T("The last 24 hours", "Son 24 saat").In(locale))
	for i := range int64(n) {
		x, ok := at[first+i*3600]
		label := time.Unix(first+i*3600, 0).In(now.Location()).Format("15:04")
		if !ok {
			label += " –"
		} else {
			if x.MS > 0 {
				label += " · " + seconds(x.MS, locale)
			}
			if x.Good < x.Secs {
				label += " · " + core.Tf("down: %s", "kapalı: %s", span(x.Secs-x.Good, locale)).In(locale)
			}
		}
		left := float64(i) * w
		fmt.Fprintf(&b, `<g><title>%s</title><rect class="hit" x="%.1f" y="0" width="%.1f" height="%g"/>`, template.HTMLEscapeString(label), left, w, h)
		if x.MS > 0 {
			y := float64(x.MS) / float64(top) * (h - 14)
			fmt.Fprintf(&b, `<rect class="col" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, left+w*.15, h-y, w*.7, y)
		}
		if ok && x.Good < x.Secs {
			part := float64(x.Secs-x.Good) / float64(x.Secs) * (h - 14)
			fmt.Fprintf(&b, `<rect class="gone" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, left+w*.15, h-max(part, 5), w*.7, max(part, 5))
		}
		b.WriteString("</g>")
	}
	b.WriteString("</svg>")
	return template.HTML(b.String())
}

func signatureHeader() string { return "X-" + brand.Name + "-Signature" }
