package panel

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
)

// What a site does with addresses and files.

func (p *Panel) SetRules(ctx context.Context, u *User, id int64, change func(*core.Rules) error) error {
	_, err := p.EditSite(ctx, u, id, func(s *Site) error { return change(&s.Rules) })
	return err
}

// Rule puts a rule in place number at of the list, or at its end when at is 0.
func Rule(r *core.Rules, at int, m core.Move) error {
	if at == 0 {
		r.Append(m)
		return nil
	}
	if at < 0 || at > len(r.Moves) {
		return core.ErrNotFound
	}
	m.Off = r.Moves[at-1].Off
	r.Moves[at-1] = m
	return nil
}

// RuleDo moves, switches or removes rule number at, or takes a header or a time away.
func RuleDo(r *core.Rules, what string, at int) error {
	i := at - 1
	switch what {
	case "no-header":
		if i < 0 || i >= len(r.Headers) {
			return core.ErrNotFound
		}
		r.Headers = slices.Delete(r.Headers, i, at)
		return nil
	case "no-keep":
		if i < 0 || i >= len(r.Keep) {
			return core.ErrNotFound
		}
		r.Keep = slices.Delete(r.Keep, i, at)
		return nil
	case "clear":
		*r = core.Rules{Follow: r.Follow}
		return nil
	case "follow", "unfollow":
		r.Follow = what == "follow"
		return nil
	}
	if i < 0 || i >= len(r.Moves) {
		return core.ErrNotFound
	}
	switch what {
	case "up", "down":
		to := i - 1
		if what == "down" {
			to = i + 1
		}
		if to >= 0 && to < len(r.Moves) {
			r.Moves[i], r.Moves[to] = r.Moves[to], r.Moves[i]
		}
	case "on", "off":
		r.Moves[i].Off = what == "off"
	case "remove":
		r.Moves = slices.Delete(r.Moves, i, at)
	default:
		return core.ErrNotFound
	}
	return nil
}

// Htaccess reads the .htaccess file in the main folder of a site. There is none when it says "".
func (p *Panel) Htaccess(ctx context.Context, u *User, s *Site) string {
	var out files.Text
	if err := p.FileCall(ctx, u, s.User, "read", files.In{Path: path.Join("sites", s.Dir, s.Public, ".htaccess")}, &out); err != nil {
		return ""
	}
	return out.Text
}

// TakeRules puts what a file of another server says into a site.
func (p *Panel) TakeRules(ctx context.Context, u *User, id int64, text, folder string) (*core.Taken, error) {
	_, t := core.ReadRules(text, folder)
	if !t.Something() {
		return nil, core.Bad("text", core.T("There is nothing in it to take over.", "İçinde aktarılacak bir şey yok."))
	}
	_, err := p.EditSite(ctx, u, id, func(s *Site) error { return s.Take(t) })
	return t, err
}

// Folder checks the place of a .htaccess file below the main folder of a site.
func Folder(s string) (string, error) {
	s = path.Clean("/" + strings.TrimSpace(s))
	if s == "/" {
		return "", nil
	}
	if strings.ContainsAny(s, "\x00\n\r\"'`$\\") || len(s) > 300 {
		return "", core.Bad("folder", core.T("This is not a folder of the site.", "Bu, sitenin bir klasörü değil."))
	}
	return s + "/", nil
}
