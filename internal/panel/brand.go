package panel

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// Brand is the name, the logo and the colour somebody sees: those of their reseller, else those the administrator chose for
// the whole panel, else ours.
type Brand struct {
	Name   string `json:"name"` // what stands beside the logo
	Logo   string `json:"-"`    // changes with the picture, "" when there is none
	Colour string `json:"-"`    // #3a6ea5, "" for ours
	Own    bool   `json:"-"`    // somebody chose the name or the logo, so nothing of ours stands beside it
}

// Mine is what was chosen for the panel of a reseller, or with 0 for the whole panel.
func (p *Panel) Mine(ctx context.Context, owner int64) (r ResellerSet) {
	if owner != 0 {
		return p.Reseller(ctx, owner)
	}
	const of = `COALESCE((SELECT value FROM settings WHERE key = 'brand_`
	_ = p.DB.QueryRowContext(ctx, `SELECT `+of+`name'), ''), `+of+`colour'), ''), `+of+`stamp'), '')`).Scan(&r.Name, &r.Colour, &r.Logo)
	return r
}

func (r ResellerSet) branded() bool { return r.Name != "" || r.Logo != "" || r.Colour != "" }

// panelBrand is how the panel looks at its own address.
func (p *Panel) panelBrand(ctx context.Context) Brand {
	r := p.Mine(ctx, 0)
	return Brand{Name: cmp.Or(r.Name, brand.Name), Logo: r.Logo, Colour: r.Colour, Own: r.Name != "" || r.Logo != ""}
}

// resellerBrand is how it looks at the address of a reseller. Without a name of its own it is the one of their account.
func (p *Panel) resellerBrand(ctx context.Context, id int64) Brand {
	r := p.Mine(ctx, id)
	b := Brand{Name: r.Name, Logo: r.Logo, Colour: r.Colour, Own: true}
	if b.Name == "" {
		_ = p.DB.QueryRowContext(ctx, `SELECT CASE name WHEN '' THEN email ELSE name END FROM users WHERE id = ?`, id).Scan(&b.Name)
	}
	if b.Colour == "" {
		b.Colour = p.Mine(ctx, 0).Colour
	}
	return b
}

// BrandOf is how the panel looks to somebody at its own address. Customers see what their reseller chose there too.
func (p *Panel) BrandOf(ctx context.Context, u *User) Brand {
	id, role, parent := u.seat()
	if role == Customer {
		id = parent
	}
	if role != Admin && id != 0 && p.Mine(ctx, id).branded() {
		return p.resellerBrand(ctx, id)
	}
	return p.panelBrand(ctx)
}

// brands finds whose brand u changes: that of a reseller, or as an administrator with 0 that of the whole panel.
func (p *Panel) brands(ctx context.Context, u *User, id int64) (owner int64, about string, err error) {
	if err := own(u); err != nil {
		return 0, "", err
	}
	if u.Role == Admin && (id == 0 || id == u.ID) {
		return 0, "", nil
	}
	r, err := p.ResellerOf(ctx, u, id)
	return r.ID, r.Email, err
}

// setBrand changes parts of a brand. The names never come from a request.
func (p *Panel) setBrand(ctx context.Context, owner int64, parts map[string]string) error {
	return store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		for col, v := range parts {
			err := error(nil)
			if owner != 0 {
				err = p.setReseller(ctx, tx, owner, col, v)
			} else {
				_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?1, ?2) ON CONFLICT (key) DO UPDATE SET value = ?2`, "brand_"+col, v)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (p *Panel) SetBrand(ctx context.Context, u *User, id int64, name string) error {
	owner, _, err := p.brands(ctx, u, id)
	if err != nil {
		return err
	}
	if name, err = core.Line("name", name, 60); err != nil {
		return err
	}
	p.Audit(ctx, u, "brand.name", name)
	return p.setBrand(ctx, owner, map[string]string{"name": name})
}

// SetColour keeps the colour of buttons and links. Pages use the shades core.ShadesOf makes of it, which can always be read.
func (p *Panel) SetColour(ctx context.Context, u *User, id int64, colour string) error {
	owner, about, err := p.brands(ctx, u, id)
	if err != nil {
		return err
	}
	if colour, err = core.Colour("colour", colour); err != nil {
		return err
	}
	p.Audit(ctx, u, "brand.colour", cmp.Or(colour, about))
	return p.setBrand(ctx, owner, map[string]string{"colour": colour})
}

// Logo is the picture with this stamp, a PNG. Everybody may see it: it stands on the sign-in page.
func (p *Panel) Logo(ctx context.Context, stamp string) ([]byte, error) {
	text := ""
	if stamp == "" {
		return nil, core.ErrNotFound
	}
	err := p.DB.QueryRowContext(ctx, `SELECT logo FROM resellers WHERE stamp = ?1
		UNION ALL SELECT value FROM settings WHERE key = 'brand_logo' AND EXISTS (SELECT 1 FROM settings WHERE key = 'brand_stamp' AND value = ?1) LIMIT 1`, stamp).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) || err == nil && text == "" {
		return nil, core.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(text)
}
