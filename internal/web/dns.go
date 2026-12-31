package web

import (
	"encoding/json"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

// zonePage is a domain with its records.
type zonePage struct {
	Zone    panel.Zone     `json:"zone"`
	DS      []string       `json:"ds"`
	Types   []string       `json:"types"`
	Answers []panel.Answer `json:"answers"` // what the name servers say about it, when there is more than one
	Kinds   []dns.Kind     `json:"-"`
}

type importPage struct {
	Zone panel.Zone          `json:"-"`
	Plan *panel.Import       `json:"plan"`
	Text string              `json:"-"`
	In   panel.ImportOptions `json:"-"`
	NS   []string            `json:"-"`
}

type secondPage struct {
	Seconds []panel.SecondState `json:"seconds"`
	Servers []panel.Server      `json:"servers"` // that could become one
	Zones   int                 `json:"zones"`
	NS      []string            `json:"nameservers"`
}

type templatePage struct {
	panel.Template
	Words any        `json:"words"`
	Kinds []dns.Kind `json:"-"`
}

func kindNames() (out []string) {
	for _, k := range dns.Kinds {
		out = append(out, k.Name)
	}
	return out
}

// recordForm fills the form of a record that is there.
func recordForm(r core.Record) (string, error) {
	m := map[string]any{"id": r.ID, "name": r.Name, "type": r.Type, "prio": r.Prio, "ttl": r.TTL}
	if r.TTL == 0 {
		m["ttl"] = 3600
	}
	for k, v := range dns.Split(r) {
		m[k] = v
	}
	b, err := json.Marshal(m)
	return string(b), err
}

// record reads a record. Kinds with several fields come from a form as those fields, and from everywhere else as one value.
func (r *req) record() (in core.Record, err error) {
	if err = r.read(&in); err == nil && in.Value == "" {
		in.Value = dns.Join(strings.ToUpper(in.Type), r.PostForm)
	}
	return in, err
}

func (s *Server) dns() {
	s.get(anyone, "/dns", "dns", func(r *req) (any, error) {
		ctx := r.Request.Context()
		all, err := r.P.Zones(ctx, r.U)
		ready := slices.ContainsFunc(s.versions(ctx, r.U.Server)["dns"], func(x engine.Software) bool { return x.Installed })
		return gin.H{"zones": all, "ready": ready, "nameservers": r.P.NameServers(ctx), "template": r.U.Staff(), "second": r.U.Role == panel.Admin}, err
	})
	s.do(anyone, "/dns", func(r *req) (*Done, error) {
		var in struct {
			User   int64  `json:"user"`
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.AddZone(r.Request.Context(), r.U, in.User, in.Domain)
		return said("The domain is ready.", "Alan adı hazır.").to("/dns/" + strconv.FormatInt(id, 10)), err
	})

	s.get(staff, "/dns/template", "dns-template", func(r *req) (any, error) {
		t, err := r.P.Template(r.Request.Context(), r.U)
		return templatePage{t, panel.TemplateWords, dns.Kinds}, err
	})
	s.do(staff, "/dns/template", func(r *req) (*Done, error) {
		in, err := r.record()
		if err != nil {
			return nil, err
		}
		return said("Saved. It counts for new domains.", "Kaydedildi. Yeni alan adları için geçerli."), r.P.SaveTemplate(r.Request.Context(), r.U, in)
	})
	s.do(staff, "/dns/template/lines/:record/remove", func(r *req) (*Done, error) {
		return said("The line is gone.", "Satır silindi."), r.P.RemoveTemplate(r.Request.Context(), r.U, r.num("record"))
	})
	s.do(staff, "/dns/template/reset", func(r *req) (*Done, error) {
		return said("The usual template is back.", "Alışılmış şablon geri geldi."), r.P.ResetTemplate(r.Request.Context(), r.U)
	})

	s.get(admin, "/dns/second", "dns-second", func(r *req) (any, error) {
		ctx := r.Request.Context()
		p := secondPage{Servers: []panel.Server{}, NS: r.P.NameServers(ctx)}
		var err error
		if p.Seconds, err = r.P.CheckSeconds(ctx, r.U); err != nil {
			return nil, err
		}
		zones, err := r.P.Zones(ctx, r.U)
		if err != nil {
			return nil, err
		}
		p.Zones = len(zones)
		all, err := r.P.Servers(ctx)
		for _, x := range all {
			// The only server cannot be its own second one.
			if x.Joined && len(all) > 1 && !slices.ContainsFunc(p.Seconds, func(o panel.SecondState) bool { return o.Server == x.ID }) {
				p.Servers = append(p.Servers, x)
			}
		}
		return p, err
	})
	key := func(r *req, d *Done, x *panel.Second) *Done {
		if x != nil && x.Server == 0 && x.Key != "" {
			return d.secret(core.T("Key for the other name server", "Diğer ad sunucusu için anahtar").In(r.U.Locale), x.KeyText())
		}
		return d
	}
	s.do(admin, "/dns/second", func(r *req) (*Done, error) {
		var in panel.NewSecond
		if err := r.read(&in); err != nil {
			return nil, err
		}
		x, err := r.P.AddSecond(r.Request.Context(), r.U, in)
		return key(r, said("The second name server is set up.", "İkinci ad sunucusu kuruldu.").to("/dns/second"), x), err
	})
	s.do(admin, "/dns/second/:id/key", func(r *req) (*Done, error) {
		x, err := r.P.NewSecondKey(r.Request.Context(), r.U, r.id())
		return key(r, said("There is a new key.", "Yeni anahtar hazır.").to("/dns/second"), x), err
	})
	s.do(admin, "/dns/second/:id/use", func(r *req) (*Done, error) {
		n, err := r.P.UseSecond(r.Request.Context(), r.U, r.id())
		if err == nil && n == 0 {
			return said("Nothing had to change.", "Değiştirilecek bir şey yoktu.").to("/dns/second"), nil
		}
		return said("The second name leads to this server now.", "İkinci ad artık bu sunucuya gidiyor.").to("/dns/second").with(map[string]int{"changed": n}), err
	})
	s.do(admin, "/dns/second/:id/remove", func(r *req) (*Done, error) {
		return said("It is no second name server any more.", "Artık ikinci ad sunucusu değil.").to("/dns/second"), r.P.RemoveSecond(r.Request.Context(), r.U, r.id())
	})

	s.get(anyone, "/dns/:id", "dns-zone", func(r *req) (any, error) {
		ctx := r.Request.Context()
		z, err := r.P.Zone(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		p := zonePage{Zone: z, Types: kindNames(), Kinds: dns.Kinds, Answers: []panel.Answer{}}
		p.DS, _ = r.P.DS(ctx, z)
		if all := r.P.Answers(ctx, z); len(all) > 1 {
			p.Answers = all
		}
		return p, nil
	})
	s.do(anyone, "/dns/:id/records", func(r *req) (*Done, error) {
		in, err := r.record()
		if err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SaveRecord(r.Request.Context(), r.U, r.id(), in)
	})
	s.do(anyone, "/dns/:id/records/:record/remove", func(r *req) (*Done, error) {
		return said("The record is gone.", "Kayıt silindi."), r.P.RemoveRecord(r.Request.Context(), r.U, r.id(), r.num("record"))
	})
	s.do(anyone, "/dns/:id/dnssec", func(r *req) (*Done, error) {
		var in struct {
			On bool `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetDNSSEC(r.Request.Context(), r.U, r.id(), in.On)
	})
	s.do(anyone, "/dns/:id/times", func(r *req) (*Done, error) {
		var in core.SOA
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetSOA(r.Request.Context(), r.U, r.id(), in)
	})
	s.do(anyone, "/dns/:id/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The domain is gone.", "Alan adı silindi.").to("/dns"), r.P.RemoveZone(r.Request.Context(), r.U, r.id(), in.Confirm)
	})

	s.get(anyone, "/dns/:id/file", "", func(r *req) (any, error) {
		name, text, err := r.P.Export(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		if wantsJSON(r.Context) {
			return gin.H{"name": name, "text": text}, nil
		}
		r.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		r.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(text))
		return nil, nil
	})
	s.get(anyone, "/dns/:id/import", "dns-import", func(r *req) (any, error) {
		z, err := r.P.Zone(r.Request.Context(), r.U, r.id())
		return importPage{Zone: z, NS: r.P.NameServers(r.Request.Context())}, err
	})
	s.do(anyone, "/dns/:id/import", func(r *req) (*Done, error) {
		var in struct {
			panel.ImportOptions
			Text   string `json:"text"`
			Ask    bool   `json:"ask"`    // the name servers that answer now
			Server string `json:"server"` // or this one
			Usual  bool   `json:"usual"`  // the template for new domains
			Take   bool   `json:"take"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		ctx := r.Request.Context()
		whole, from := true, ""
		var err error
		switch {
		case in.Ask:
			from = in.Server
			in.Text, whole, err = r.P.AskOthers(ctx, r.U, r.id(), in.Server)
			if err == nil && strings.TrimSpace(in.Text) == "" {
				err = core.Conflict(core.T("The name server answered, but showed no records.", "Ad sunucusu yanıt verdi, ama hiç kayıt göstermedi."))
			}
		case in.Usual:
			in.Text, err = r.P.TemplateText(ctx, r.U, r.id())
		}
		if err != nil {
			return nil, err
		}
		if in.Take {
			done, err := r.P.TakeImport(ctx, r.U, r.id(), in.Text, in.ImportOptions)
			if err != nil {
				return nil, err
			}
			return said("The records are here now.", "Kayıtlar artık burada.").to("/dns/" + r.Param("id")).with(done), nil
		}
		z, err := r.P.Zone(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		p := importPage{Zone: z, Text: in.Text, In: in.ImportOptions}
		if p.Plan, err = r.P.PlanImport(ctx, r.U, r.id(), in.Text, in.ImportOptions); err != nil {
			return nil, err
		}
		p.Plan.Whole, p.Plan.From = whole, from
		if wantsJSON(r.Context) {
			return said("Nothing has changed yet.", "Henüz hiçbir şey değişmedi.").with(p.Plan), nil
		}
		return nil, s.show(r.Context, http.StatusOK, "dns-import", r.U, p)
	})
}
