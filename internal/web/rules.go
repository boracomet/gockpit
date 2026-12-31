package web

import (
	"cmp"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// What a site does with addresses and files, and what a file of another server means here.

type rulesPage struct {
	Facts  []named      `json:"facts"`
	Groups []named      `json:"groups"`
	Ready  []readyRules `json:"ready"`
	As     string       `json:"as"`   // htaccess, nginx or litespeed
	Text   string       `json:"text"` // the rules of the site in the words of that server
	Misses bool         `json:"misses"`
	Can    bool         `json:"can"`   // the web server of the site does not read .htaccess files, so the panel can
	Found  int          `json:"found"` // lines of that file
	Left   int          `json:"left"`  // those that have no counterpart here
	Read   *core.Taken  `json:"read,omitempty"`
	Kind   string       `json:"kind,omitempty"` // of the file that was read
	Source string       `json:"source,omitempty"`
	Folder string       `json:"folder,omitempty"`
}

type named struct {
	Name  string    `json:"name"`
	Title core.Text `json:"title"`
}

func rulesAs(r *core.Rules, as, domain string) string {
	switch as {
	case "nginx":
		return r.Server(domain)
	case "litespeed":
		return r.LiteSpeed()
	}
	return r.Htaccess()
}

func (s *Server) rulesPage(r *req) (*rulesPage, *panel.Site, error) {
	x, err := r.P.Site(r.Request.Context(), r.U, r.id())
	if err != nil {
		return nil, nil, err
	}
	p := &rulesPage{As: r.Query("as")}
	if !slices.Contains([]string{"nginx", "litespeed"}, p.As) {
		p.As = "htaccess"
	}
	if !x.Rules.Empty() {
		p.Text, p.Misses = rulesAs(&x.Rules, p.As, x.Domain), p.As == "litespeed" && x.Rules.LiteSpeedMisses()
	}
	for _, f := range core.Facts {
		p.Facts = append(p.Facts, named{f.Name, f.Title})
	}
	for _, g := range core.FileGroups {
		p.Groups = append(p.Groups, named{g.Name, g.Title})
	}
	for _, k := range core.RulesReady {
		if len(k.Kinds) == 0 || slices.Contains(k.Kinds, x.Kind) {
			p.Ready = append(p.Ready, readyRules{k.Name, k.Title, k.Note})
		}
	}
	// Apache and LiteSpeed read the file of a PHP site themselves.
	if p.Can = x.Kind == core.KindStatic || x.Kind == core.KindPHP && !x.Apache() && !x.LiteSpeed(); p.Can {
		if text := r.P.Htaccess(r.Request.Context(), r.U, &x); len(text) <= 256<<10 {
			t := core.ReadHtaccess(text, "")
			p.Found, p.Left = len(t.Lines), t.Left()
		}
	}
	return p, &x, nil
}

func (s *Server) rules() {
	s.get(anyone, "/sites/:id/rules", "site-rules", func(r *req) (any, error) {
		p, _, err := s.rulesPage(r)
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "rules", p)
	})
	set := func(path string, f func(r *req) (func(*core.Rules) error, error)) {
		s.do(anyone, "/sites/:id/rules"+path, func(r *req) (*Done, error) {
			change, err := f(r)
			if err != nil {
				return nil, err
			}
			return said("Saved.", "Kaydedildi."), r.P.SetRules(r.Request.Context(), r.U, r.id(), change)
		})
	}
	set("/move", func(r *req) (func(*core.Rules) error, error) {
		// Programs send a whole rule; the form asks in plain words.
		var in struct {
			At   int        `json:"at"`
			Move *core.Move `json:"move"`
			How  string     `json:"how"`
			Path string     `json:"path"`
			Not  bool       `json:"not"`
			Any  bool       `json:"any"`
			Code int        `json:"code"`
			To   string     `json:"to"`
			Drop bool       `json:"drop"`
			On   bool       `json:"on"`
			Note string     `json:"note"`
			Fact string     `json:"fact"`
			Is   string     `json:"is"`
			Text string     `json:"text"`
			More string     `json:"fact2"`
			Is2  string     `json:"is2"`
			Txt2 string     `json:"text2"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		m := in.Move
		if m == nil {
			match, err := core.PathPattern(in.How, in.Path)
			if err != nil {
				return nil, err
			}
			m = &core.Move{Match: match, Not: in.Not, Any: in.Any, Code: in.Code, To: in.To, On: in.On, Note: in.Note}
			if in.Drop {
				m.Query = "drop"
			}
			for _, c := range [][3]string{{in.Fact, in.Is, in.Text}, {in.More, in.Is2, in.Txt2}} {
				if c[0] == "" {
					continue
				}
				is, not := strings.CutPrefix(c[1], "not-")
				q := core.Cond{What: c[0], Is: is, Text: c[2], Not: not}
				switch is {
				case "has": // plain words, not a pattern
					q.Is, q.Any = "like", true
					if q.Text = regexp.QuoteMeta(strings.TrimSpace(c[2])); q.Text == "" {
						return nil, core.Bad("text", core.T("Say what it has to contain.", "Neyi içermesi gerektiğini yazın."))
					}
				case "file", "folder":
					q.What = "path"
				case "same":
					if q.What == "address" && (strings.EqualFold(q.Text, "me") || strings.EqualFold(q.Text, "ben")) {
						q.Text = ip(r.Context)
					}
				}
				m.If = append(m.If, q)
			}
		}
		return func(x *core.Rules) error { return panel.Rule(x, in.At, *m) }, nil
	})
	set("/header", func(r *req) (func(*core.Rules) error, error) {
		var in core.Header
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Files = core.FilesNamed(in.Files); in.Files == "^/" {
			in.Files = ""
		}
		return func(x *core.Rules) error { x.Add(core.Rules{Headers: []core.Header{in}}); return nil }, nil
	})
	set("/keep", func(r *req) (func(*core.Rules) error, error) {
		var in core.Keep
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Files = core.FilesNamed(in.Files); in.Type == "" && in.Files == "" {
			in.Files = "^/"
		}
		return func(x *core.Rules) error { x.Add(core.Rules{Keep: []core.Keep{in}}); return nil }, nil
	})
	set("/files", func(r *req) (func(*core.Rules) error, error) {
		var in struct {
			Index   string            `json:"index"`
			List    bool              `json:"list"`
			Charset string            `json:"charset"`
			Types   map[string]string `json:"types"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return func(x *core.Rules) error {
			x.Index, x.List, x.Charset, x.Types = strings.FieldsFunc(in.Index, func(c rune) bool { return c == ',' || c == ' ' }), in.List, strings.TrimSpace(in.Charset), nil
			for e, t := range in.Types {
				x.Add(core.Rules{Types: map[string]string{strings.ToLower(strings.TrimPrefix(e, ".")): strings.ToLower(t)}})
			}
			return nil
		}, nil
	})
	set("/ready", func(r *req) (func(*core.Rules) error, error) {
		var in struct {
			Name    string `json:"name"`
			Address string `json:"address"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return func(x *core.Rules) error { return x.Ready(in.Name, cmp.Or(in.Address, ip(r.Context))) }, nil
	})
	set("/do/:what", func(r *req) (func(*core.Rules) error, error) {
		var in struct {
			At int `json:"at"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return func(x *core.Rules) error { return panel.RuleDo(x, r.Param("what"), in.At) }, nil
	})
	// A file of another server: first it is shown what it means here, then it can be taken over.
	s.do(anyone, "/sites/:id/rules/read", func(r *req) (*Done, error) {
		var in struct {
			Text   string `json:"text"`
			Folder string `json:"folder"`
			Found  bool   `json:"found"` // the .htaccess file that lies in the site
			Take   bool   `json:"take"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		folder, err := panel.Folder(in.Folder)
		if err != nil {
			return nil, err
		}
		p, x, err := s.rulesPage(r)
		if err != nil {
			return nil, err
		}
		if in.Found {
			in.Text = r.P.Htaccess(r.Request.Context(), r.U, x)
		}
		if len(in.Text) > 256<<10 {
			return nil, core.Bad("text", core.T("This is too long.", "Bu çok uzun."))
		}
		if strings.TrimSpace(in.Text) == "" {
			return nil, core.Bad("text", core.T("Paste the file first.", "Önce dosyayı yapıştırın."))
		}
		if in.Take {
			t, err := r.P.TakeRules(r.Request.Context(), r.U, r.id(), in.Text, folder)
			if err != nil {
				return nil, err
			}
			return said("The rules are in place.", "Kurallar eklendi.").to("/sites/" + r.Param("id") + "/rules").with(t), nil
		}
		p.Kind, p.Read = core.ReadRules(in.Text, folder)
		if wantsJSON(r.Context) {
			return said("Nothing has changed yet.", "Henüz hiçbir şey değişmedi.").with(map[string]any{"kind": p.Kind, "read": p.Read, "htaccess": p.Read.Rules.Htaccess(), "nginx": p.Read.Rules.Server(x.Domain), "litespeed": p.Read.Rules.LiteSpeed()}), nil
		}
		p.Source, p.Folder = in.Text, in.Folder
		d, err := s.sitePage(r, "rules", p)
		if err != nil {
			return nil, err
		}
		return nil, s.show(r.Context, http.StatusOK, "site-rules", r.U, d)
	})
}
