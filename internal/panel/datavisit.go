package panel

import (
	"context"
	"slices"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// Which tool opens a database is decided by the administrator, for each kind of database.

func toolKey(kind string) string { return "tool:" + kind }

// ToolTitles are the names people know.
var ToolTitles = map[string]string{"phpmyadmin": "phpMyAdmin", "adminer": "Adminer"}

// ToolFor is the tool that opens this kind of database on a server with these programs, "" when there is none.
func (p *Panel) ToolFor(ctx context.Context, kind string, programs []engine.Software) string {
	can := []string{}
	for _, t := range core.DBKindOf(kind).Tools {
		if slices.ContainsFunc(programs, func(s engine.Software) bool { return s.Name == t && s.Installed }) {
			can = append(can, t)
		}
	}
	if want := p.Setting(ctx, toolKey(kind)); slices.Contains(can, want) {
		return want
	}
	if len(can) > 0 {
		return can[0]
	}
	return ""
}

// Tools is what the administrator chose for every kind of database.
func (p *Panel) Tools(ctx context.Context) map[string]string {
	out := map[string]string{}
	for _, k := range core.DBKinds {
		if out[k.Name] = p.Setting(ctx, toolKey(k.Name)); out[k.Name] == "" {
			out[k.Name] = k.Tools[0]
		}
	}
	return out
}

func (p *Panel) SetTools(ctx context.Context, u *User, in map[string]string) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	for kind, tool := range in {
		if !slices.Contains(core.DBKindOf(kind).Tools, tool) {
			return core.Bad(kind, core.T("This tool cannot open this database.", "Bu araç bu veritabanını açamaz."))
		}
		if err := p.SetSetting(ctx, toolKey(kind), tool); err != nil {
			return err
		}
		p.Audit(ctx, u, "db.tool", kind+": "+tool)
	}
	return nil
}

// DataVisit is a database that is open in a tool.
type DataVisit struct {
	ID     string // at the engine
	Server int64
	DB     Database
	Tool   string
}

// OpenVisit opens a database in the tool the administrator chose.
func (p *Panel) OpenVisit(ctx context.Context, u *User, id int64) (v DataVisit, err error) {
	d, account, err := p.Database(ctx, u, id)
	if err != nil {
		return v, err
	}
	done, err := p.writing(ctx, d.User) // the server ends the open ones itself when it pauses the account
	if err != nil {
		return v, err
	}
	defer done()
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return v, err
	}
	var programs []engine.Software
	if err := c.Call(ctx, "software.list", struct{}{}, &programs, nil); err != nil {
		return v, err
	}
	v = DataVisit{Server: d.Server, DB: d, Tool: p.ToolFor(ctx, d.Engine, programs)}
	if v.Tool == "" {
		return v, core.Conflict(core.Tf("No tool for %s is installed. The administrator finds them under Programs.", "%s için bir araç kurulu değil. Yönetici bunları Programlar altında bulur.", d.Kind()))
	}
	var out struct{ ID string }
	in := map[string]string{"engine": d.Engine, "account": account, "name": d.Name, "tool": v.Tool, "locale": u.Locale}
	if err := c.Call(ctx, "visit.open", in, &out, nil); err != nil {
		return v, err
	}
	v.ID = out.ID
	p.Audit(ctx, u, "db.open", d.Name)
	return v, nil
}

func (p *Panel) CloseVisit(ctx context.Context, v DataVisit) {
	if c, err := p.Engine(ctx, v.Server); err == nil {
		_ = c.Call(ctx, "visit.close", map[string]string{"id": v.ID}, nil, nil)
	}
}
