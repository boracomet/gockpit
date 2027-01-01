package panel

import (
	"context"

	"github.com/boracomet/gockpit/internal/core"
)

// ComposeFile is a compose file and what is needed beside it.
type ComposeFile struct {
	Compose string            `json:"compose" form:"compose"`
	Main    string            `json:"main" form:"main"` // the service visitors reach, when the file leaves it open
	Vars    map[string]string `json:"vars" form:"vars"` // what the file asks for, as in .env
}

// SetCompose gives a site the containers of a compose file. What is different here comes back in words.
func (p *Panel) SetCompose(ctx context.Context, u *User, id int64, in ComposeFile) (task int64, notes []core.Text, err error) {
	task, err = p.EditSite(ctx, u, id, func(s *Site) error {
		if s.Kind != core.KindContainer {
			return core.Conflict(core.T("This site has no container.", "Bu sitenin kapsayıcısı yok."))
		}
		if in.Main == "" {
			in.Main = s.Container.Name
			if c, err := core.Compose(in.Compose, in.Main, in.Vars); err != nil && core.AsError(err).Field == "main" && c.Main == "" {
				in.Main = "" // the file has other names now
			}
		}
		c, err := core.Compose(in.Compose, in.Main, in.Vars)
		if err != nil {
			return err
		}
		c.Container.Data, c.Container.User = s.Container.Data, s.Container.User
		s.Container, s.App.Env, s.App.Start = c.Container, c.Env, c.Start
		notes = c.Notes
		return nil
	})
	return task, notes, err
}

// fromCompose fills in a new site.
func (in *NewSite) fromCompose() (notes []core.Text, err error) {
	c, err := core.Compose(in.Compose, in.Main, in.Vars)
	if err != nil {
		return nil, err
	}
	in.Kind, in.Image, in.Mounts, in.Env, in.Start, in.beside, in.called = core.KindContainer, c.Container.Image, c.Container.Mounts, c.Env, c.Start, c.Container.Beside, c.Container.Name
	if in.Inside == 0 {
		in.Inside = c.Container.Inside
	}
	return c.Notes, nil
}
