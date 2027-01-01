package web

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// Who may come into a site.

type gatePage struct {
	Lands  []core.Land       `json:"lands"` // all countries, the chosen ones first
	You    string            `json:"you"`   // the address of whoever looks
	Land   string            `json:"land"`  // and its country
	Ready  any               `json:"ready"`
	Try    *panel.Verdict    `json:"try,omitempty"`
	Tried  map[string]string `json:"tried"`
	Method []string          `json:"methods"`
}

type readyRules struct {
	Name  string    `json:"name"`
	Title core.Text `json:"title"`
	Note  core.Text `json:"note"`
}

func landName(code, locale string) string {
	switch code {
	case "":
		return core.T("unknown country", "ülkesi bilinmiyor").In(locale)
	case core.AtHome:
		return core.T("this server or a private network", "bu sunucu ya da özel bir ağ").In(locale)
	}
	return core.LandName(code).In(locale)
}

func fromText(r core.GateRule, locale string) string {
	if len(r.From) == 0 {
		return core.T("everybody", "herkes").In(locale)
	}
	var out []string
	lands, nets := r.Split()
	for _, c := range lands {
		out = append(out, landName(c, locale))
	}
	out = append(out, nets...)
	if len(out) > 6 {
		out = append(out[:5], core.Tf("%d more", "%d tane daha", len(out)-5).In(locale))
	}
	return strings.Join(out, ", ")
}

// inOrder makes names sort as people of both languages expect.
var inOrder = strings.NewReplacer("Ç", "C{", "Ğ", "G{", "İ", "I{", "Ö", "O{", "Ş", "S{", "Ü", "U{", "ç", "c{", "ğ", "g{", "ı", "h{", "ö", "o{", "ş", "s{", "ü", "u{", "Å", "A{", "ô", "o", "é", "e", "ã", "a", "í", "i")

// The other languages take a letter with a sign for the letter below it.
var inOrderElse = strings.NewReplacer("Ä", "A", "Á", "A", "Å", "A", "Í", "I", "Ö", "O", "Ü", "U", "ä", "a", "á", "a", "ã", "a", "ç", "c", "é", "e", "í", "i", "ñ", "n{", "ö", "o", "ó", "o", "ô", "o", "ü", "u", "ú", "u")

func (s *Server) gates() {
	s.get(anyone, "/sites/:id/gate", "site-gate", func(r *req) (any, error) {
		ctx := r.Request.Context()
		x, err := r.P.Site(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		p := gatePage{Lands: core.Lands(), You: ip(r.Context), Method: core.GateMethods, Tried: map[string]string{}}
		order := inOrderElse
		if r.U.Locale == "tr" {
			order = inOrder
		}
		slices.SortFunc(p.Lands, func(a, b core.Land) int {
			on := func(l core.Land) int {
				if slices.Contains(x.Gate.Lands, l.Code) {
					return 0
				}
				return 1
			}
			return cmp.Or(on(a)-on(b), strings.Compare(order.Replace(a.Name.In(r.U.Locale)), order.Replace(b.Name.In(r.U.Locale))))
		})
		if p.You != "" {
			p.Land, _ = r.P.LandOf(ctx, r.U, x.ID, p.You, false)
		}
		var ready []readyRules
		for _, k := range core.GateReady {
			ready = append(ready, readyRules{k.Name, k.Title, k.Note})
		}
		p.Ready = ready
		for _, k := range []string{"address", "path", "method", "agent"} {
			p.Tried[k] = strings.TrimSpace(r.Query(k))
		}
		if p.Tried["address"] != "" {
			a, err := netip.ParseAddr(p.Tried["address"])
			if err != nil {
				return nil, core.Bad("address", core.T("Write an IP address such as 203.0.113.7.", "203.0.113.7 gibi bir IP adresi yazın."))
			}
			v, err := r.P.TryGate(ctx, r.U, x.ID, core.Visitor{Address: a, Path: cmp.Or(p.Tried["path"], "/"), Method: cmp.Or(strings.ToUpper(p.Tried["method"]), "GET"), Agent: p.Tried["agent"]})
			if err != nil {
				return nil, err
			}
			p.Try = &v
		}
		return s.sitePage(r, "gate", p)
	})
	s.do(anyone, "/sites/:id/gate", func(r *req) (*Done, error) {
		var in struct {
			Mode  string          `json:"mode"`
			Lands []string        `json:"lands"`
			Rules []core.GateRule `json:"rules"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetGate(r.Request.Context(), r.U, r.id(), func(g *core.Gate) error {
			g.Mode, g.Lands = in.Mode, in.Lands
			if in.Rules != nil {
				g.Rules = in.Rules
			}
			return nil
		})
	})
	s.do(anyone, "/sites/:id/gate/rules", func(r *req) (*Done, error) {
		var in struct {
			At int `json:"at"`
			core.GateRule
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		var from []string
		for _, l := range in.From {
			for _, f := range strings.FieldsFunc(l, func(c rune) bool { return c == ',' || c == ' ' || c == ';' || c == '\t' }) {
				if strings.EqualFold(f, "me") || strings.EqualFold(f, "ben") {
					f = ip(r.Context)
				}
				from = append(from, f)
			}
		}
		in.From = from
		var agents []string
		for _, l := range in.Agents {
			agents = append(agents, strings.Split(l, ",")...)
		}
		in.Agents = agents
		return said("Saved.", "Kaydedildi."), r.P.SetGate(r.Request.Context(), r.U, r.id(), func(g *core.Gate) error { return panel.GateRule(g, in.At, in.GateRule) })
	})
	s.do(anyone, "/sites/:id/gate/ready", func(r *req) (*Done, error) {
		var in struct {
			Name    string `json:"name"`
			Address string `json:"address"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The rules are in place.", "Kurallar eklendi."), r.P.SetGate(r.Request.Context(), r.U, r.id(), func(g *core.Gate) error {
			return panel.GateReady(g, in.Name, cmp.Or(in.Address, ip(r.Context)))
		})
	})
	s.do(anyone, "/sites/:id/gate/do/:what", func(r *req) (*Done, error) {
		var in struct {
			At int `json:"at"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetGate(r.Request.Context(), r.U, r.id(), func(g *core.Gate) error { return panel.GateDo(g, r.Param("what"), in.At) })
	})
}
