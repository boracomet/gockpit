package panel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// An extension is a program of somebody else that stands in the panel's menu. It runs at an address of its own, in
// another tab or in a frame of the panel that it cannot get out of: what it gets is a person who clicked, with a ticket that says who they are. For anything more it
// needs an app password or the signed messages, which people hand out themselves.

// Extension is one of them.
type Extension struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	About   string `json:"about,omitempty"`
	URL     string `json:"url,omitempty"` // only administrators see it here
	Who     string `json:"who"`           // customer: everybody, reseller: those who sell, admin: administrators
	Place   string `json:"place"`         // tab: a tab of the browser, page: a page of the panel, site: a page of every website
	Off     bool   `json:"off,omitempty"`
	Created int64  `json:"created"`
	secret  string
}

// Ticket is what an extension learns about the person. There is no e-mail address in it: it travels in an address.
type Ticket struct {
	Extension int64  `json:"extension"`
	Panel     string `json:"panel"`
	User      int64  `json:"user"`
	Parent    int64  `json:"parent,omitempty"`
	Role      string `json:"role"`
	Account   string `json:"account,omitempty"`
	Locale    string `json:"locale"`
	Site      int64  `json:"site,omitempty"` // the website it was opened at
	Domain    string `json:"domain,omitempty"`
	Until     int64  `json:"until"`
	Once      string `json:"once"` // another one each time, so that an extension can refuse the same ticket twice
}

// Where an extension opens
const (
	ExtensionTab  = "tab"
	ExtensionPage = "page"
	ExtensionSite = "site"
)

const (
	mostExtensions = 50
	extensionLife  = 60
	extensionCols  = `id, name, about, url, who, off, created, secret, place`
)

var errTicket = core.Conflict(core.T("Only the person themself can open an extension, signed in to the panel.", "Bir eklentiyi yalnızca kişinin kendisi, panele giriş yapmışken açabilir."))

func scanExtension(scan func(...any) error) (e Extension, err error) {
	return e, scan(&e.ID, &e.Name, &e.About, &e.URL, &e.Who, &e.Off, &e.Created, &e.secret, &e.Place)
}

// sees tells whether an extension is there for somebody.
func (e *Extension) sees(u *User) bool {
	switch {
	case u.Mate != nil || u.Scope != "":
		return false
	case u.Role == Admin:
		return true
	case e.Off:
		return false
	}
	return e.Who == Customer || e.Who == Reseller && u.Role == Reseller
}

// Extensions are those somebody may open. Administrators see all.
func (p *Panel) Extensions(ctx context.Context, u *User) ([]Extension, error) {
	all, err := store.Query(ctx, p.DB, scanExtension, `SELECT `+extensionCols+` FROM extensions ORDER BY name, id`)
	out := []Extension{}
	for _, e := range all {
		if !e.sees(u) {
			continue
		}
		if u.Role != Admin {
			e.URL = ""
		}
		out = append(out, e)
	}
	return out, err
}

func (p *Panel) extension(ctx context.Context, u *User, id int64) (Extension, error) {
	e, err := scanExtension(p.DB.QueryRowContext(ctx, `SELECT `+extensionCols+` FROM extensions WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !e.sees(u) {
		return e, core.ErrNotFound
	}
	return e, err
}

func (e *Extension) fix() (err error) {
	if e.Name, err = core.Line("name", e.Name, 40); err != nil {
		return err
	}
	if e.Name == "" {
		return core.Bad("name", core.T("Give the extension a name.", "Eklentiye bir ad verin."))
	}
	if e.About, err = core.Line("about", e.About, 200); err != nil {
		return err
	}
	e.URL = strings.TrimSpace(e.URL)
	a, err := url.Parse(e.URL)
	if err != nil || len(e.URL) > 500 || a.Scheme != "https" || a.Hostname() == "" || a.User != nil || a.Fragment != "" || strings.ContainsAny(e.URL, " \"<>\\") {
		return core.Bad("url", core.T("Write a full address that starts with https://.", "https:// ile başlayan tam bir adres yazın."))
	}
	if a.Query().Has("ticket") {
		return core.Bad("url", core.T("Leave “ticket” out of the address. The panel adds it.", "Adreste “ticket” olmasın. Onu panel ekler."))
	}
	if e.Who != Customer && e.Who != Reseller && e.Who != Admin {
		return core.Bad("who", core.T("Say who sees it: customer, reseller or admin.", "Kimin göreceğini yazın: customer, reseller ya da admin."))
	}
	if e.Place == "" {
		e.Place = ExtensionTab
	}
	if e.Place != ExtensionTab && e.Place != ExtensionPage && e.Place != ExtensionSite {
		return core.Bad("place", core.T("Say where it opens: tab, page or site.", "Nerede açılacağını yazın: tab, page ya da site."))
	}
	return nil
}

// AddExtension takes one in. The secret is what it checks tickets with; it is shown this one time.
func (p *Panel) AddExtension(ctx context.Context, u *User, e Extension) (id int64, secret string, err error) {
	if u.Role != Admin {
		return 0, "", core.ErrDenied
	}
	if err := e.fix(); err != nil {
		return 0, "", err
	}
	secret = core.Secret(32)
	err = store.Tx(ctx, p.DB, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM extensions`).Scan(&n); err != nil {
			return err
		}
		if n >= mostExtensions {
			return core.Conflict(core.Tf("There are %d extensions already. Remove one first.", "Zaten %d eklenti var. Önce birini kaldırın.", n))
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO extensions (name, about, url, who, off, place, secret, created) VALUES (?,?,?,?,?,?,?,?)`, e.Name, e.About, e.URL, e.Who, e.Off, e.Place, p.Box.Seal("extension", secret), p.now())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return 0, "", err
	}
	p.Audit(ctx, u, "extension.add", e.Name)
	return id, secret, nil
}

// SetExtension changes one. Its secret stays.
func (p *Panel) SetExtension(ctx context.Context, u *User, e Extension) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	if _, err := p.extension(ctx, u, e.ID); err != nil {
		return err
	}
	if err := e.fix(); err != nil {
		return err
	}
	_, err := p.DB.ExecContext(ctx, `UPDATE extensions SET name = ?, about = ?, url = ?, who = ?, off = ?, place = ? WHERE id = ?`, e.Name, e.About, e.URL, e.Who, e.Off, e.Place, e.ID)
	p.Audit(ctx, u, "extension.set", e.Name)
	return err
}

// ExtensionSecret makes a new secret. Tickets signed with the old one are worth nothing from then on.
func (p *Panel) ExtensionSecret(ctx context.Context, u *User, id int64) (string, error) {
	if u.Role != Admin {
		return "", core.ErrDenied
	}
	e, err := p.extension(ctx, u, id)
	if err != nil {
		return "", err
	}
	secret := core.Secret(32)
	_, err = p.DB.ExecContext(ctx, `UPDATE extensions SET secret = ? WHERE id = ?`, p.Box.Seal("extension", secret), id)
	p.Audit(ctx, u, "extension.secret", e.Name)
	return secret, err
}

func (p *Panel) RemoveExtension(ctx context.Context, u *User, id int64) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	e, err := p.extension(ctx, u, id)
	if err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `DELETE FROM extensions WHERE id = ?`, id)
	p.Audit(ctx, u, "extension.remove", e.Name)
	return err
}

// OpenExtension is the address somebody goes to, with a ticket for one minute. A program with an app password gets none:
// it could be somebody else at the extension. An extension that stands at websites is opened at one, and only at one this
// person may see.
func (p *Panel) OpenExtension(ctx context.Context, u *User, id, site int64) (e Extension, to string, err error) {
	if e, err = p.extension(ctx, u, id); err != nil {
		return e, "", err
	}
	to, err = p.ticketFor(ctx, u, &e, site)
	return e, to, err
}

func (p *Panel) ticketFor(ctx context.Context, u *User, e *Extension, site int64) (string, error) {
	var x Site
	if (e.Place == ExtensionSite) != (site != 0) {
		if site != 0 {
			return "", core.ErrNotFound
		}
		return "", core.Bad("site", core.T("This extension belongs to a website. Say which one.", "Bu eklenti bir web sitesine ait. Hangisi olduğunu belirtin."))
	}
	if site != 0 {
		var err error
		if x, err = p.Site(ctx, u, site); err != nil {
			return "", err
		}
	}
	if u.Via != "" || u.ReadOnly || u.By != nil {
		return "", errTicket
	}
	if e.Off {
		return "", core.Conflict(core.T("This extension is switched off.", "Bu eklenti kapalı."))
	}
	secret, err := p.Box.Open("extension", e.secret)
	if err != nil {
		return "", err
	}
	host, _ := p.PanelOf(ctx, u.ID)
	t := Ticket{Extension: e.ID, Panel: p.Scheme + "://" + host, User: u.ID, Parent: u.Parent, Role: u.Role, Account: u.Account, Locale: u.Locale, Site: x.ID, Domain: x.Domain, Until: p.now() + extensionLife, Once: core.Secret(16)}
	a, err := url.Parse(e.URL)
	if err != nil {
		return "", err
	}
	q := a.Query()
	q.Set("ticket", t.sign(secret))
	a.RawQuery = q.Encode()
	return a.String(), nil
}

// sign writes a ticket as two parts with a dot between: the JSON in base64url, and the HMAC-SHA256 of that text in hex.
func (t Ticket) sign(secret string) string {
	raw, _ := json.Marshal(t)
	body := base64.RawURLEncoding.EncodeToString(raw)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return body + "." + hex.EncodeToString(m.Sum(nil))
}
