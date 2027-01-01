package panel

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/builder"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
)

// The site builder. What somebody makes lies in a hidden file in the folder of the website, beside what visitors see: it
// belongs to the customer, counts as their space and goes along with backups and moves. Going online writes plain files.

const buildFile = ".builder.json"

// Build is a website in the builder. Site is nil before somebody began.
type Build struct {
	Site     *builder.Site  `json:"site"`
	Pictures []string       `json:"pictures"`
	Folder   string         `json:"folder"`              // where the pictures go
	Not      *core.Text     `json:"not,omitempty"`       // why there is no builder here
	Open     bool           `json:"open,omitempty"`      // something changed since it went online
	PHP      bool           `json:"needs_php,omitempty"` // there is a form, and nothing that could take the words in
	Messages int            `json:"messages"`
	Left     []Left         `json:"left,omitempty"` // of the things in a shop that somebody counted
	Sold     map[string]int `json:"-"`
}

// Left is a thing of a shop and how many of it there still are.
type Left struct {
	Page  string `json:"page"`
	Title string `json:"title"`
	Left  string `json:"left"`
}

func notFound(err error) bool { return err != nil && core.AsError(err).Status == 404 }

// builds says why a website cannot be made in the builder.
func builds(s *Site) error {
	switch {
	case s.Kind != core.KindStatic && s.Kind != core.KindPHP:
		return core.Conflict(core.T("The site builder makes plain pages. This website runs a program of its own.", "Site oluşturucu düz sayfalar yapar. Bu sitede kendi programı çalışıyor."))
	case s.Git.URL != "":
		return core.Conflict(core.T("The files of this website come from Git. The next deployment would overwrite the pages.", "Bu sitenin dosyaları Git'ten geliyor. Bir sonraki dağıtım sayfaların üzerine yazardı."))
	}
	return nil
}

func (p *Panel) buildRead(ctx context.Context, u *User, s *Site) (*builder.Site, error) {
	var t files.Text
	if err := p.FileCall(ctx, u, s.User, "read", files.In{Path: path.Join("sites", s.Dir, buildFile)}, &t); err != nil {
		return nil, err
	}
	return builder.Read(t.Text)
}

func (p *Panel) buildWrite(ctx context.Context, u *User, s *Site, b *builder.Site) error {
	raw, err := json.MarshalIndent(b, "", " ")
	if err != nil {
		return err
	}
	return p.FileCall(ctx, u, s.User, "write", files.In{Path: path.Join("sites", s.Dir, buildFile), Text: string(raw)}, nil)
}

// names lists a folder of a customer; one that is not there is empty.
func (p *Panel) names(ctx context.Context, u *User, user int64, dir string) ([]string, error) {
	var f files.Folder
	if err := p.FileCall(ctx, u, user, "list", files.In{Path: dir}, &f); err != nil {
		if notFound(err) {
			err = nil
		}
		return nil, err
	}
	out := []string{}
	for _, x := range f.Files {
		if !x.Dir {
			out = append(out, x.Name)
		}
	}
	return out, nil
}

// Build is what the builder knows about a website.
func (p *Panel) Build(ctx context.Context, u *User, id int64) (Build, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return Build{}, err
	}
	out := Build{Pictures: []string{}, Folder: path.Join("sites", s.Dir, s.Public, builder.Pictures)}
	if err := builds(&s); err != nil {
		out.Not = &core.AsError(err).Msg
		return out, nil
	}
	if out.Site, err = p.buildRead(ctx, u, &s); notFound(err) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	all, err := p.names(ctx, u, s.User, out.Folder)
	for _, n := range all {
		if builder.IsPicture(n) {
			out.Pictures = append(out.Pictures, n)
		}
	}
	out.PHP = out.Site.HasForm() && s.Kind != core.KindPHP
	if err == nil {
		out.Messages, err = p.countMessages(ctx, u, &s)
	}
	if err == nil {
		out.Sold, err = p.sold(ctx, u, &s, out.Site)
	}
	for _, x := range out.Site.Pages {
		for _, t := range x.Parts {
			for _, i := range t.Items {
				if i.Stock != "" {
					out.Left = append(out.Left, Left{x.File(), i.Title, i.Left(out.Sold)})
				}
			}
		}
	}
	out.Open = out.Site.Online == 0 || out.Site.Changed > out.Site.Online
	return out, err
}

// BeginBuild starts a website in the builder. Nothing of it can be seen from outside yet.
func (p *Panel) BeginBuild(ctx context.Context, u *User, id int64, start, name string, again bool) error {
	s, err := p.Site(ctx, u, id)
	if err == nil {
		err = builds(&s)
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		name = s.Title()
	}
	b, err := builder.Begin(start, name, core.Locale(u.Locale))
	if err != nil {
		return err
	}
	defer p.turn("build:" + s.Dir + s.Account)()
	old, err := p.buildRead(ctx, u, &s)
	if !notFound(err) && !again {
		return core.Conflict(core.T("There is already a beginning. Say that you want to begin again.", "Zaten bir başlangıç var. Baştan başlamak istediğinizi belirtin."))
	}
	if old != nil {
		b.Written, b.Online = old.Written, old.Online
	}
	b.Changed = max(time.Now().Unix(), b.Online+1)
	return p.buildWrite(ctx, u, &s, b)
}

// EditBuild changes what is in the builder. Two windows do not write over each other.
func (p *Panel) EditBuild(ctx context.Context, u *User, id int64, f func(b *builder.Site) error) error {
	s, err := p.Site(ctx, u, id)
	if err == nil {
		err = builds(&s)
	}
	if err != nil {
		return err
	}
	defer p.turn("build:" + s.Dir + s.Account)()
	b, err := p.buildRead(ctx, u, &s)
	if err != nil {
		return err
	}
	written, online := b.Written, b.Online
	if err := f(b); err != nil {
		return err
	}
	b.Written, b.Online, b.Changed = written, online, max(time.Now().Unix(), online+1)
	if err := b.Fix(); err != nil {
		return err
	}
	return p.buildWrite(ctx, u, &s, b)
}

// SetBuild takes in a whole website at once, for programs and the command line.
func (p *Panel) SetBuild(ctx context.Context, u *User, id int64, in builder.Site) error {
	if err := in.Fix(); err != nil {
		return err
	}
	err := p.EditBuild(ctx, u, id, func(b *builder.Site) error { *b = in; return nil })
	if !notFound(err) {
		return err
	}
	if err := p.BeginBuild(ctx, u, id, "empty", in.Name, false); err != nil {
		return err
	}
	return p.EditBuild(ctx, u, id, func(b *builder.Site) error { *b = in; return nil })
}

// Publish writes the pages where visitors see them. Files that somebody else made stay, unless replace is said, and then
// they go to the bin.
func (p *Panel) Publish(ctx context.Context, u *User, id int64, replace bool) error {
	s, err := p.Site(ctx, u, id)
	if err == nil {
		err = builds(&s)
	}
	if err != nil {
		return err
	}
	defer p.turn("build:" + s.Dir + s.Account)()
	b, err := p.buildRead(ctx, u, &s)
	if err != nil {
		return err
	}
	if b.HasForm() && s.Kind != core.KindPHP {
		return &core.Error{Status: 409, Code: "php", Msg: core.T("A form needs PHP, and this website has only plain files. Switch PHP on first.", "Form için PHP gerekir; bu sitede yalnızca düz dosyalar var. Önce PHP'yi açın.")}
	}
	names, all, err := b.Files(s.Domain, s.Public)
	if err != nil {
		return err
	}
	dir := path.Join("sites", s.Dir, s.Public)
	there, err := p.names(ctx, u, s.User, dir)
	if err != nil {
		return err
	}
	if s.Kind == core.KindPHP && slices.Contains(there, "index.php") {
		return core.Conflict(core.T("There is a program in this website: index.php. Visitors would see it and not the pages.", "Bu sitede bir program var: index.php. Ziyaretçiler sayfaları değil onu görürdü."))
	}
	ours := func(name string) bool {
		var t files.Text
		err := p.FileCall(ctx, u, s.User, "read", files.In{Path: path.Join(dir, name)}, &t)
		return err == nil && (builder.Made(t.Text) || strings.Contains(t.Text, "Upload your files and this page is gone."))
	}
	var alien, old []string
	for _, n := range there {
		if _, writes := all[n]; writes && !ours(n) {
			alien = append(alien, n)
		} else if !writes && slices.Contains(b.Written, n) && ours(n) {
			old = append(old, path.Join(dir, n))
		}
	}
	if len(alien) > 0 && !replace {
		return &core.Error{Status: 409, Code: "replace", Field: "replace", Msg: core.Tf("These files are already there and were not made here: %s. Say that they may go to the bin.", "Bu dosyalar zaten var ve burada yapılmamış: %s. Çöp kutusuna gidebileceklerini belirtin.", files.Look(strings.Join(alien, ", ")))}
	}
	for i, n := range alien {
		alien[i] = path.Join(dir, n)
	}
	if len(alien) > 0 {
		if err := p.FileCall(ctx, u, s.User, "remove", files.In{Paths: alien}, nil); err != nil {
			return err
		}
	}
	for _, n := range names {
		if err := p.FileCall(ctx, u, s.User, "write", files.In{Path: path.Join(dir, n), Text: all[n]}, nil); err != nil {
			return err
		}
	}
	if len(old) > 0 {
		if err := p.FileCall(ctx, u, s.User, "remove", files.In{Paths: old}, nil); err != nil {
			return err
		}
	}
	p.Audit(ctx, u, "site.publish", s.Domain)
	b.Written, b.Online = names, max(time.Now().Unix(), b.Changed)
	if s.Cache {
		_ = p.PurgeSite(ctx, u, id)
	}
	return p.buildWrite(ctx, u, &s, b)
}

// DropBuild ends the builder for a website. The pages that are online stay.
func (p *Panel) DropBuild(ctx context.Context, u *User, id int64) error {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return err
	}
	defer p.turn("build:" + s.Dir + s.Account)()
	return p.FileCall(ctx, u, s.User, "remove", files.In{Paths: []string{path.Join("sites", s.Dir, buildFile)}}, nil)
}

// BuildPHP turns a website of plain files into one with PHP, so that its forms work. It goes on in the background.
func (p *Panel) BuildPHP(ctx context.Context, u *User, id int64) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err == nil {
		err = builds(&s)
	}
	if err != nil || s.Kind == core.KindPHP {
		return 0, err
	}
	v := p.usual(ctx, s.Server, core.KindPHP)
	return p.EditSite(ctx, u, id, func(x *Site) error {
		x.Kind, x.PHP = core.KindPHP, core.PHP{Version: v}
		return nil
	})
}

// sold is what visitors ordered since somebody counted the things of a shop.
func (p *Panel) sold(ctx context.Context, u *User, s *Site, b *builder.Site) (map[string]int, error) {
	if !b.HasStock() {
		return nil, nil
	}
	var t files.Text
	err := p.FileCall(ctx, u, s.User, "read", files.In{Path: path.Join("sites", s.Dir, builder.Messages, builder.StockFile)}, &t)
	if err != nil && ctx.Err() == nil { // no order yet, or no file at all
		return nil, nil
	}
	return builder.Sold(t.Text), err
}

const mostMessages = 100 // shown at once, the newest first

func (p *Panel) messageNames(ctx context.Context, u *User, s *Site) ([]string, error) {
	all, err := p.names(ctx, u, s.User, path.Join("sites", s.Dir, builder.Messages))
	all = slices.DeleteFunc(all, func(n string) bool { return !builder.IsMessage(n) })
	slices.Sort(all)
	slices.Reverse(all)
	return all, err
}

func (p *Panel) countMessages(ctx context.Context, u *User, s *Site) (int, error) {
	all, err := p.messageNames(ctx, u, s)
	return len(all), err
}

// FormMessages are what visitors wrote into the forms of a website, the newest first, and how many there are.
func (p *Panel) FormMessages(ctx context.Context, u *User, id int64) ([]builder.Message, int, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return nil, 0, err
	}
	names, err := p.messageNames(ctx, u, &s)
	if err != nil {
		return nil, 0, err
	}
	out := []builder.Message{}
	for _, n := range names[:min(len(names), mostMessages)] {
		var t files.Text
		if err := p.FileCall(ctx, u, s.User, "read", files.In{Path: path.Join("sites", s.Dir, builder.Messages, n)}, &t); err != nil {
			if ctx.Err() != nil {
				return nil, 0, err
			}
			continue // gone in the meantime, or no file at all
		}
		if m, ok := builder.ReadMessage(n, t.Text); ok {
			out = append(out, m)
		}
	}
	return out, len(names), nil
}

// RemoveMessage puts a message into the bin of the file manager.
func (p *Panel) RemoveMessage(ctx context.Context, u *User, id int64, message string) error {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return err
	}
	if !builder.IsMessage(message + ".json") {
		return core.ErrNotFound
	}
	return p.FileCall(ctx, u, s.User, "remove", files.In{Paths: []string{path.Join("sites", s.Dir, builder.Messages, message+".json")}}, nil)
}
