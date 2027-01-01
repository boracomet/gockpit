package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/builder"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The site builder: a list of parts on one side, the page as visitors will see it on the other.

type buildPage struct {
	panel.Build
	Starts []builder.Start `json:"starts,omitempty"`
	Kinds  []builder.Kind  `json:"kinds"`
	Looks  []builder.Look  `json:"looks"`
	Fonts  []builder.Font  `json:"fonts"`
	At     int             `json:"-"` // the page that is open
	Page   *builder.Page   `json:"-"`
	Parts  []partView      `json:"-"`
}

type partView struct {
	N     int
	Part  builder.Part
	Kind  builder.Kind
	Items []itemView
	Last  bool
}

type itemView struct {
	N    int
	Item builder.Item
	Left string
	New  bool
}

type partForm struct {
	Page string `json:"page"`
	At   int    `json:"at"` // the number of the part, 0 for a new one at the end
	builder.Part
}

func pageOf(b *builder.Site, name string) (*builder.Page, error) {
	if i := b.Find(name); i >= 0 {
		return &b.Pages[i], nil
	}
	return nil, core.Bad("page", core.T("There is no such page.", "Böyle bir sayfa yok."))
}

// example is what a new part says until somebody writes over it, so that it can be seen in the page at once.
func example(k builder.Kind, locale string) builder.Part {
	say := func(t core.Text) string { return t.In(locale) }
	p := builder.Part{Kind: k.Name, Title: say(k.Title)}
	if k.Name == "text" || k.Name == "beside" {
		p.Text = say(core.T("Write your text here.", "Metninizi buraya yazın."))
	}
	if k.Each("text") {
		p.Items = []builder.Item{{Title: say(core.T("First entry", "Birinci öğe")), Text: say(core.T("Write your text here.", "Metninizi buraya yazın."))}}
	}
	if k.Name == "shop" {
		p.Items[0].Price = "10.00 €"
		if locale == "tr" {
			p.Items[0].Price = "100 ₺"
		}
	}
	return p
}

func (s *Server) build() {
	at := func(r *req, page string) string {
		if page == "index" {
			page = ""
		}
		to := "/sites/" + strconv.FormatInt(r.id(), 10) + "/build"
		if page != "" {
			to += "?page=" + url.QueryEscape(page)
		}
		return to
	}
	s.get(anyone, "/sites/:id/build", "site-build", func(r *req) (any, error) {
		b, err := r.P.Build(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		v := buildPage{Build: b, Kinds: builder.Kinds, Looks: builder.Looks, Fonts: builder.Fonts}
		if b.Site == nil {
			v.Starts = builder.Starts
			return s.sitePage(r, "build", v)
		}
		v.At = max(b.Site.Find(r.Query("page")), 0)
		v.Page = &b.Site.Pages[v.At]
		for i, p := range v.Page.Parts {
			k, _ := builder.KindOf(p.Kind)
			w := partView{N: i + 1, Part: p, Kind: k, Last: i == len(v.Page.Parts)-1}
			if k.Items != nil {
				for j, x := range p.Items {
					w.Items = append(w.Items, itemView{N: j + 1, Item: x, Left: x.Left(b.Sold)})
				}
				for n := len(p.Items) + 1; n <= min(len(p.Items)+3, builder.MaxItems); n++ {
					w.Items = append(w.Items, itemView{N: n, New: true})
				}
			}
			v.Parts = append(v.Parts, w)
		}
		h := r.Writer.Header()
		h.Set("Content-Security-Policy", h.Get("Content-Security-Policy")+"; frame-src 'self'")
		return s.sitePage(r, "build", v)
	})

	// The page as it will be. It has no script and may not load one, so it can stand in a frame of the panel.
	s.router.GET("/sites/:id/build/see/*file", s.in(anyone, func(r *req) error {
		name := strings.TrimPrefix(r.Param("file"), "/")
		h := r.Writer.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'")
		b, err := r.P.Build(r.Request.Context(), r.U, r.id())
		if err != nil {
			return err
		}
		if b.Site == nil {
			return core.ErrNotFound
		}
		if pic, ok := strings.CutPrefix(name, builder.Pictures+"/"); ok {
			if !slices.Contains(b.Pictures, pic) {
				return core.ErrNotFound
			}
			x, err := r.P.Site(r.Request.Context(), r.U, r.id())
			if err != nil {
				return err
			}
			// The same way as in the file manager, which knows what a picture may do.
			r.Request.URL.RawQuery = url.Values{"path": {path.Join(b.Folder, pic)}, "user": {strconv.FormatInt(x.User, 10)}}.Encode()
			return s.fileView(&req{Context: &gin.Context{Request: r.Request, Writer: r.Writer}, s: r.s, U: r.U, P: r.P})
		}
		if name == builder.Style {
			r.Data(http.StatusOK, "text/css; charset=utf-8", []byte(b.Site.CSS()))
			return nil
		}
		i := b.Site.Find(name)
		if i < 0 {
			return core.ErrNotFound
		}
		page, err := b.Site.HTML(i)
		if err == nil {
			r.Data(http.StatusOK, "text/html; charset=utf-8", page)
		}
		return err
	}))

	// A whole website at once
	s.do(anyone, "/sites/:id/build", func(r *req) (*Done, error) {
		var in struct {
			Site    *builder.Site `json:"site"`
			Publish bool          `json:"publish"`
			Replace bool          `json:"replace"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Site == nil {
			return nil, core.Bad("site", core.T("The website is missing.", "Site eksik."))
		}
		if err := r.P.SetBuild(r.Request.Context(), r.U, r.id(), *in.Site); err != nil {
			return nil, err
		}
		if in.Publish {
			return said("The pages are online.", "Sayfalar yayında."), r.P.Publish(r.Request.Context(), r.U, r.id(), in.Replace)
		}
		return said("Saved. Visitors see it once you put it online.", "Kaydedildi. Yayımladığınızda ziyaretçiler görür."), nil
	})
	s.do(anyone, "/sites/:id/build/start", func(r *req) (*Done, error) {
		var in struct {
			Start string `json:"start"`
			Name  string `json:"name"`
			Again bool   `json:"again"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Ready. Now write your own words.", "Hazır. Şimdi kendi sözlerinizi yazın.").to(at(r, "")), r.P.BeginBuild(r.Request.Context(), r.U, r.id(), in.Start, in.Name, in.Again)
	})
	s.do(anyone, "/sites/:id/build/look", func(r *req) (*Done, error) {
		return said("Saved.", "Kaydedildi."), r.P.EditBuild(r.Request.Context(), r.U, r.id(), func(b *builder.Site) error {
			in := struct {
				Name string `json:"name"`
				Lang string `json:"lang"`
				Look string `json:"look"`
				Font string `json:"font"`
				Foot string `json:"foot"`
			}{b.Name, b.Lang, b.Look, b.Font, b.Foot}
			if err := r.read(&in); err != nil {
				return err
			}
			b.Name, b.Lang, b.Look, b.Font, b.Foot = in.Name, in.Lang, in.Look, in.Font, in.Foot
			return nil
		})
	})
	s.do(anyone, "/sites/:id/build/page", func(r *req) (*Done, error) {
		var in struct {
			Page  string `json:"page"` // the old address, "" with New
			New   bool   `json:"new"`
			Slug  string `json:"slug"`
			Title string `json:"title"`
			About string `json:"about"`
			Hide  bool   `json:"hide"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		slug := ""
		err := r.P.EditBuild(r.Request.Context(), r.U, r.id(), func(b *builder.Site) error {
			if in.New {
				slug = in.Slug
				if slug == "" {
					slug = builder.Slug(in.Title)
				}
				b.Pages = append(b.Pages, builder.Page{Slug: slug, Title: in.Title, About: in.About, Hide: in.Hide, Parts: []builder.Part{{Kind: "text", Title: in.Title, Text: core.T("Write your text here.", "Metninizi buraya yazın.").In(r.U.Locale)}}})
				return nil
			}
			p, err := pageOf(b, in.Page)
			if err != nil {
				return err
			}
			old := p.File()
			p.Title, p.About, p.Hide = in.Title, in.About, in.Hide
			if p.Slug != "" && in.Slug != "" {
				p.Slug = in.Slug
			}
			if slug = p.Slug; p.File() != old {
				b.Relink(old, p.File())
			}
			return nil
		})
		return said("Saved.", "Kaydedildi.").to(at(r, slug)), err
	})
	s.do(anyone, "/sites/:id/build/part", func(r *req) (*Done, error) {
		var in partForm
		if err := r.read(&in); err != nil {
			return nil, err
		}
		form := r.Request.PostForm != nil
		had := []string{}
		if form {
			in.Items = nil
			for n := 1; n <= builder.MaxItems; n++ {
				get := func(f string) string { return r.Request.PostForm.Get("item" + strconv.Itoa(n) + "_" + f) }
				in.Items = append(in.Items, builder.Item{Title: get("title"), Text: get("text"), Price: get("price"), Picture: get("picture"), Link: get("link"), Stock: get("stock"), Lot: get("lot")})
				had = append(had, get("had"))
			}
		}
		return said("Saved.", "Kaydedildi.").to(at(r, in.Page)), r.P.EditBuild(r.Request.Context(), r.U, r.id(), func(b *builder.Site) error {
			p, err := pageOf(b, in.Page)
			if err != nil {
				return err
			}
			if in.At == 0 {
				k, ok := builder.KindOf(in.Kind)
				if ok && form {
					in.Part = example(k, r.U.Locale)
				}
				p.Parts = append(p.Parts, in.Part)
				return nil
			}
			if in.At < 1 || in.At > len(p.Parts) {
				return core.ErrNotFound
			}
			if in.Kind == "" {
				in.Kind = p.Parts[in.At-1].Kind
			}
			for i := range had {
				in.Items[i].Recount(had[i], p.Parts[in.At-1].Items)
			}
			p.Parts[in.At-1] = in.Part
			return nil
		})
	})
	s.do(anyone, "/sites/:id/build/do/:what", func(r *req) (*Done, error) {
		var in struct {
			Page string `json:"page"`
			At   int    `json:"at"`
			To   int    `json:"to"` // for move: the place it gets
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		what, ctx := r.Param("what"), r.Request.Context()
		if what == "drop" {
			return said("The builder is empty. The pages that are online stay.", "Oluşturucu boşaltıldı. Yayındaki sayfalar duruyor.").to(at(r, "")), r.P.DropBuild(ctx, r.U, r.id())
		}
		if what == "php" {
			task, err := r.P.BuildPHP(ctx, r.U, r.id())
			return said("PHP is switched on. After that you can put the pages online.", "PHP açılıyor. Bitince sayfaları yayımlayabilirsiniz.").task(task).to(at(r, in.Page)), err
		}
		next := in.Page
		err := r.P.EditBuild(ctx, r.U, r.id(), func(b *builder.Site) error {
			n := b.Find(in.Page)
			if n < 0 {
				return core.ErrNotFound
			}
			switch what {
			case "page-remove":
				if n == 0 {
					return core.Conflict(core.T("The first page has to stay.", "İlk sayfa kalmalı."))
				}
				next = ""
				b.Relink(b.Pages[n].File(), "index.html")
				b.Pages = slices.Delete(b.Pages, n, n+1)
				return nil
			case "page-up":
				if n < 2 {
					return core.Conflict(core.T("This page is in front already.", "Bu sayfa zaten en önde."))
				}
				b.Pages[n-1], b.Pages[n] = b.Pages[n], b.Pages[n-1]
				return nil
			}
			l, i := b.Pages[n].Parts, in.At-1
			if i < 0 || i >= len(l) {
				return core.ErrNotFound
			}
			switch {
			case what == "up" && i > 0:
				l[i-1], l[i] = l[i], l[i-1]
			case what == "down" && i < len(l)-1:
				l[i+1], l[i] = l[i], l[i+1]
			case what == "move":
				if in.To < 1 || in.To > len(l) {
					return core.ErrNotFound
				}
				x := l[i]
				l = slices.Insert(slices.Delete(l, i, i+1), in.To-1, x)
			case what == "copy":
				c := l[i]
				c.Items = slices.Clone(c.Items)
				l = slices.Insert(l, i+1, c)
			case what == "remove":
				l = slices.Delete(l, i, i+1)
			case what != "up" && what != "down":
				return core.ErrNotFound
			}
			b.Pages[n].Parts = l
			return nil
		})
		return said("Saved.", "Kaydedildi.").to(at(r, next)), err
	})
	s.do(anyone, "/sites/:id/build/publish", func(r *req) (*Done, error) {
		var in struct {
			Replace bool `json:"replace"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The pages are online.", "Sayfalar yayında."), r.P.Publish(r.Request.Context(), r.U, r.id(), in.Replace)
	})
}

func (s *Server) messages() {
	s.get(anyone, "/sites/:id/messages", "site-messages", func(r *req) (any, error) {
		all, n, err := r.P.FormMessages(r.Request.Context(), r.U, r.id())
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "build", gin.H{"messages": all, "count": n})
	})
	s.do(anyone, "/sites/:id/messages/:message/remove", func(r *req) (*Done, error) {
		return said("Deleted. It lies in the bin of the file manager.", "Silindi. Dosya yöneticisinin çöp kutusunda duruyor.").to("/sites/" + strconv.FormatInt(r.id(), 10) + "/messages"), r.P.RemoveMessage(r.Request.Context(), r.U, r.id(), r.Param("message"))
	})
}

// shortBuild leaves the website around the builder out of an answer to a program.
func shortBuild(_ *req, raw []byte, _ map[string]any) (any, error) {
	var p struct {
		Extra map[string]any `json:"extra"`
	}
	err := json.Unmarshal(raw, &p)
	return p.Extra, err
}
