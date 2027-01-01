package panel

import (
	"context"

	"github.com/boracomet/gockpit/internal/core"
)

// Caches tells what fast memory somebody has for the own sites. id 0 is u.
func (p *Panel) Caches(ctx context.Context, u *User, id int64) ([]core.Cache, error) {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return nil, err
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return nil, err
	}
	var out []core.Cache
	err = c.Call(ctx, "cache.get", map[string]string{"name": t.Account}, &out, nil)
	return out, err
}

// SetCache switches one on with this much memory in MB, or off with 0. The sites start anew, because they have to learn
// where it is.
func (p *Panel) SetCache(ctx context.Context, u *User, id int64, name string, memory int) (int64, error) {
	t, err := p.Person(ctx, u, id)
	if err != nil {
		return 0, err
	}
	title := ""
	for _, k := range core.CacheKinds {
		if k.Name == name {
			title = k.Title
		}
	}
	if title == "" {
		return 0, core.ErrNotFound
	}
	c, err := p.Engine(ctx, t.Server)
	if err != nil {
		return 0, err
	}
	if err := p.Away(ctx, t.ID); err != nil {
		return 0, err
	}
	if !t.ready {
		if err := p.applyAccount(ctx, t.ID, core.Password()); err != nil {
			return 0, err
		}
	}
	do, what := core.Tf("Switch %s on", "%s açılıyor", title), "cache.on"
	if memory == 0 {
		do, what = core.Tf("Switch %s off", "%s kapatılıyor", title), "cache.off"
	}
	p.Audit(ctx, u, what, title+" "+t.Account)
	return p.Start(ctx, u, do, "/databases", func(ctx context.Context, log func(string)) error {
		done, err := p.writing(ctx, t.ID)
		if err != nil {
			return err
		}
		defer done()
		return c.Call(ctx, "cache.set", map[string]any{"account": t.Account, "name": name, "memory": memory}, nil, log)
	})
}
