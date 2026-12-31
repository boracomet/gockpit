package web

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// oldPage shows the sites of another server before anything happens.
type oldPage struct {
	panel.OldAsk
	Kept    bool           `json:"kept,omitempty"` // they come from the file somebody uploaded
	Old     *core.Old      `json:"old"`
	People  []panel.User   `json:"people,omitempty"`
	Servers []panel.Server `json:"servers,omitempty"`
}

// Files tells whether there is something to copy.
func (p *oldPage) Files() bool {
	for _, s := range p.Old.Sites {
		if s.Copy != "" || len(s.Beside) > 0 {
			return true
		}
	}
	return false
}

// Ready are the sites that can be taken over.
func (p *oldPage) Ready() (n int) {
	for _, s := range p.Old.Sites {
		if s.Why == (core.Text{}) {
			n++
		}
	}
	return n
}

func (s *Server) oldPage(r *req, in panel.OldAsk) (*oldPage, error) {
	ctx := r.Request.Context()
	p := &oldPage{OldAsk: in}
	var err error
	if p.Old, err = r.P.OldLook(ctx, r.U, in); err != nil {
		return nil, err
	}
	if p.Old != nil {
		p.Kept = !in.Here && in.Path == "" && in.Text == ""
		p.Old.Quiet()
	}
	if r.U.Staff() {
		if p.People, err = r.P.People(ctx, r.U, ""); err != nil {
			return nil, err
		}
	}
	if r.U.Role == panel.Admin && r.U.Mate == nil {
		if p.Servers, err = r.P.Servers(ctx); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (s *Server) takeover() {
	s.get(anyone, "/takeover", "takeover", func(r *req) (any, error) {
		in := panel.OldAsk{Path: strings.TrimSpace(r.Query("path"))}
		in.Here, _ = strconv.ParseBool(r.Query("here"))
		if n := r.Query("server"); n != "" {
			var err error
			if in.Server, err = strconv.ParseInt(n, 10, 64); err != nil {
				return nil, core.ErrNotFound
			}
		}
		return s.oldPage(r, in)
	})
	s.router.PUT("/takeover/put", s.in(anyone, func(r *req) error {
		raw, err := io.ReadAll(io.LimitReader(r.Request.Body, core.MaxArchive+1))
		if err != nil {
			return err
		}
		if len(raw) > core.MaxArchive {
			return core.Bad("file", core.Tf("This is too large, %d MB at most. Only the folder with the settings is needed, not the files of the sites.", "Bu çok büyük, en fazla %d MB. Yalnızca ayarların klasörü gerekir, sitelerin dosyaları değil.", core.MaxArchive>>20))
		}
		if err := r.P.OldKeep(r.U, raw); err != nil {
			return err
		}
		r.JSON(http.StatusOK, Done{OK: true, Message: core.T("Read. Nothing has changed yet.", "Okundu. Henüz hiçbir şey değişmedi.").In(r.U.Locale)})
		return nil
	}))
	// Settings somebody pasted. They are not kept: the page sends them along when the sites are chosen.
	s.do(anyone, "/takeover/read", func(r *req) (*Done, error) {
		var in panel.OldAsk
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if len(in.Text) > core.MaxArchive {
			return nil, core.Bad("text", core.T("This is too long.", "Bu çok uzun."))
		}
		if strings.TrimSpace(in.Text) == "" && !in.Here && in.Path == "" {
			return nil, core.Bad("text", core.T("Paste the settings first.", "Önce ayarları yapıştırın."))
		}
		p, err := s.oldPage(r, in)
		if err != nil {
			return nil, err
		}
		if wantsJSON(r.Context) {
			return said("Nothing has changed yet.", "Henüz hiçbir şey değişmedi.").with(p.Old), nil
		}
		return nil, s.show(r.Context, http.StatusOK, "takeover", r.U, p)
	})
	s.do(anyone, "/takeover", func(r *req) (*Done, error) {
		var in panel.OldTake
		if err := r.read(&in); err != nil {
			return nil, err
		}
		n, err := r.P.OldTake(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		return said("The sites are being made.", "Siteler oluşturuluyor.").to("/sites").task(n), nil
	})
	s.do(anyone, "/takeover/forget", func(r *req) (*Done, error) {
		return said("Forgotten.", "Silindi.").to("/takeover"), r.P.OldDrop(r.U)
	})
}

// shortOld leaves out what an AI does not need: a server with many sites has thousands of lines.
func shortOld(r *req, raw []byte, _ map[string]any) (any, error) {
	var v struct {
		Old  *core.Old `json:"old"`
		Data *core.Old `json:"data"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if v.Old == nil {
		v.Old = v.Data
	}
	if v.Old == nil {
		return map[string]any{"note": "Nothing was given yet. Use here, path or the text of the settings."}, nil
	}
	l := r.U.Locale
	lines := func(in []core.OldLine) (out []string) {
		for _, x := range in {
			out = append(out, x.File+":"+strconv.Itoa(x.At)+" "+x.Text+" — "+x.Note.In(l))
		}
		return out[:min(len(out), 40)]
	}
	sites := []map[string]any{}
	for _, s := range v.Old.Sites {
		facts := []string{}
		for _, f := range s.Facts() {
			facts = append(facts, f.Title.In(l)+": "+f.Value.In(l))
		}
		x := map[string]any{"domain": s.Site.Domain, "kind": s.Site.Kind, "from": s.Server + " " + s.At, "facts": facts, "exactly_the_same": len(s.Exact()), "a_little_different": lines(s.Near()), "left_out": lines(s.Left())}
		if s.Why != (core.Text{}) {
			x["cannot_be_taken_over"] = s.Why.In(l)
		}
		sites = append(sites, x)
	}
	return map[string]any{"sites": sites, "outside_of_sites": lines(v.Old.Lines)}, nil
}
