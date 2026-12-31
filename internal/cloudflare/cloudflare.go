// Package cloudflare speaks to the API of Cloudflare with the token of a customer. It knows only the calls the panel
// needs, and it never creates or orders anything that costs money.
package cloudflare

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"

	"github.com/boracomet/gockpit/internal/core"
)

// Address is where the API of Cloudflare answers.
const Address = "https://api.cloudflare.com/client/v4"

type Client struct {
	Base  string // Address, or a stand-in
	Token string
}

var web = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Refusal is an answer of Cloudflare that is not a yes.
type Refusal struct {
	Status int
	Code   int
	Said   string
}

func (r *Refusal) Error() string {
	return fmt.Sprintf("cloudflare %d/%d: %s", r.Status, r.Code, r.Said)
}

// Denied tells whether the token has no right to do this.
func Denied(err error) bool {
	var r *Refusal
	return errors.As(err, &r) && (r.Status == http.StatusUnauthorized || r.Status == http.StatusForbidden || r.Code == 10000 || r.Code == 9109)
}

// Missing tells whether the thing does not exist.
func Missing(err error) bool {
	var r *Refusal
	return errors.As(err, &r) && r.Status == http.StatusNotFound
}

// explain turns a refusal into a sentence. right is what the token needs for this.
func explain(err error, right string) error {
	var r *Refusal
	if !errors.As(err, &r) {
		return (&core.Error{Status: 502, Code: "cloudflare", Msg: core.T("Cloudflare does not answer. Try again in a moment.", "Cloudflare yanıt vermiyor. Biraz sonra yeniden deneyin.")}).With(err)
	}
	switch {
	case r.Status == http.StatusTooManyRequests:
		return (&core.Error{Status: 429, Code: "cloudflare", Msg: core.T("Cloudflare asks for a short break. Try again in a few minutes.", "Cloudflare kısa bir ara istiyor. Birkaç dakika sonra yeniden deneyin.")}).With(err)
	case Denied(err) && right != "":
		return (&core.Error{Status: 409, Code: "cloudflare_right", Msg: core.Tf("Your token may not do this. It needs the right “%s”.", "Anahtarınızın buna yetkisi yok. “%s” yetkisi gerekiyor.", right)}).With(err)
	case Denied(err):
		return (&core.Error{Status: 409, Code: "cloudflare_token", Msg: core.T("Cloudflare does not accept this token. It may have expired or been deleted.", "Cloudflare bu anahtarı kabul etmiyor. Süresi dolmuş ya da silinmiş olabilir.")}).With(err)
	}
	return (&core.Error{Status: 409, Code: "cloudflare", Msg: core.Tf("Cloudflare said: %s", "Cloudflare'in yanıtı: %s", r.Said)}).With(err)
}

type page struct {
	Page  int `json:"page"`
	Pages int `json:"total_pages"`
}

func (c *Client) ask(ctx context.Context, method, path string, in, out any) (p page, err error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return p, err
		}
		body = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return p, err
	}
	r.Header.Set("Authorization", "Bearer "+c.Token)
	r.Header.Set("User-Agent", "hosting-panel")
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := web.Do(r)
	if err != nil {
		return p, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return p, err
	}
	var a struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Info    page            `json:"result_info"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Chain   []struct {
				Message string `json:"message"`
			} `json:"error_chain"`
		} `json:"errors"`
	}
	bad := json.Unmarshal(raw, &a)
	if bad != nil || !a.Success || res.StatusCode >= 300 {
		f := &Refusal{Status: res.StatusCode, Said: res.Status}
		var said []string
		for _, e := range a.Errors {
			if f.Code == 0 {
				f.Code = e.Code
			}
			said = append(said, e.Message)
			for _, m := range e.Chain {
				said = append(said, m.Message)
			}
		}
		if len(said) > 0 {
			f.Said = strings.Join(said, " ")
		}
		if len(f.Said) > 500 {
			f.Said = f.Said[:500]
		}
		return p, f
	}
	if out != nil && len(a.Result) > 0 {
		if err := json.Unmarshal(a.Result, out); err != nil {
			return p, err
		}
	}
	return a.Info, nil
}

// id keeps a value that came from outside from changing the path of a call: two dots would lead to something else.
func id(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, s)
	return cmp.Or(s, "none")
}

func all[T any](ctx context.Context, c *Client, path string, size int) ([]T, error) {
	out := []T{}
	mark := "?"
	if strings.Contains(path, "?") {
		mark = "&"
	}
	for n := 1; n <= 40; n++ {
		var part []T
		p, err := c.ask(ctx, http.MethodGet, path+mark+"per_page="+strconv.Itoa(size)+"&page="+strconv.Itoa(n), nil, &part)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		if len(part) == 0 || n >= p.Pages {
			break
		}
	}
	return out, nil
}

// The rights a token needs, as Cloudflare calls them.
const (
	RightZone     = "Zone: Zone: Read"
	RightDNS      = "Zone: DNS: Edit"
	RightSettings = "Zone: Zone Settings: Edit"
	RightPurge    = "Zone: Cache Purge: Purge"
	RightCache    = "Zone: Cache Rules: Edit"
	RightTunnel   = "Account: Cloudflare Tunnel: Edit"
	RightBalance  = "Zone: Load Balancers: Edit, Account: Load Balancing: Monitors And Pools: Edit"
)

// TokenLink opens the page for a new token with most rights already chosen. Cloudflare leaves out names it does not
// know, so the page of the panel lists all rights in words too.
func TokenLink(name string) string {
	keys, _ := json.Marshal([]map[string]string{{"key": "zone", "type": "read"}, {"key": "dns", "type": "edit"}, {"key": "zone_settings", "type": "edit"}, {"key": "cache", "type": "purge"}, {"key": "cache_settings", "type": "edit"}, {"key": "argotunnel", "type": "edit"}})
	return "https://dash.cloudflare.com/profile/api-tokens?" + url.Values{"permissionGroupKeys": {string(keys)}, "accountId": {"*"}, "zoneId": {"all"}, "name": {name}}.Encode()
}

// Check asks whether the token is alive.
func (c *Client) Check(ctx context.Context) error {
	var t struct {
		Status string `json:"status"`
	}
	_, err := c.ask(ctx, http.MethodGet, "/user/tokens/verify", nil, &t)
	if Denied(err) {
		// A token that belongs to an account and not to a person answers elsewhere. Whoever sees domains is alive.
		if _, e := c.ask(ctx, http.MethodGet, "/zones?per_page=5", nil, nil); e == nil {
			return nil
		}
	}
	if err != nil {
		return explain(err, "")
	}
	if t.Status != "active" {
		return explain(&Refusal{Status: http.StatusForbidden, Said: t.Status}, "")
	}
	return nil
}

// Can tries what can be tried without changing anything. A right that is not in the answer cannot be tried.
func (c *Client) Can(ctx context.Context, z Zone) map[string]bool {
	zone, account := "/zones/"+id(z.ID), "/accounts/"+id(z.Account.ID)
	out := map[string]bool{RightZone: true}
	for right, path := range map[string]string{RightDNS: zone + "/dns_records?per_page=5", RightSettings: zone + "/settings/ssl", RightCache: zone + "/rulesets/phases/" + cachePhase + "/entrypoint",
		RightTunnel: account + "/cfd_tunnel?per_page=5", RightBalance: account + "/load_balancers/pools"} {
		_, err := c.ask(ctx, http.MethodGet, path, nil, nil)
		if err == nil || Missing(err) {
			out[right] = true
		} else if Denied(err) {
			out[right] = false
		}
	}
	return out
}

type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"` // active, pending, moved …
	Paused  bool   `json:"paused"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
	Plan struct {
		Name string `json:"name"`
	} `json:"plan"`
	NameServers []string `json:"name_servers"`
	Permissions []string `json:"permissions"`
}

// Live tells whether the world asks Cloudflare for this domain.
func (z Zone) Live() bool { return z.Status == "active" && !z.Paused }

func (c *Client) Zones(ctx context.Context) ([]Zone, error) {
	z, err := all[Zone](ctx, c, "/zones?order=name", 50)
	if err != nil {
		return nil, explain(err, RightZone)
	}
	for i := range z {
		z[i].Name = plain(z[i].Name)
	}
	return z, nil
}

// plain writes a name the way the panel keeps it, with xn-- instead of letters such as ğ.
func plain(name string) string {
	if a, err := idna.ToASCII(name); err == nil {
		return strings.ToLower(a)
	}
	return name
}

func (c *Client) Zone(ctx context.Context, zone string) (z Zone, err error) {
	if _, err = c.ask(ctx, http.MethodGet, "/zones/"+id(zone), nil, &z); err != nil {
		if Missing(err) {
			return z, core.ErrNotFound
		}
		return z, explain(err, RightZone)
	}
	return z, nil
}

// Records

type Record struct {
	ID        string         `json:"id,omitempty"`
	Type      string         `json:"type"`
	Name      string         `json:"name"` // the whole name
	Content   string         `json:"content,omitempty"`
	TTL       int            `json:"ttl"` // 1 means that Cloudflare decides
	Priority  *int           `json:"priority,omitempty"`
	Proxied   bool           `json:"proxied"`
	Proxiable bool           `json:"proxiable,omitempty"`
	Comment   string         `json:"comment,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

// Address tells whether the record says where a name leads.
func (r Record) Address() bool { return r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME" }

func (c *Client) Records(ctx context.Context, zone string) ([]Record, error) {
	r, err := all[Record](ctx, c, "/zones/"+id(zone)+"/dns_records?order=name", 100)
	if err != nil {
		return nil, explain(err, RightDNS)
	}
	for i := range r {
		r[i].Name = plain(r[i].Name)
	}
	return r, nil
}

// Named are the records of one name.
func (c *Client) Named(ctx context.Context, zone, name string) ([]Record, error) {
	r, err := all[Record](ctx, c, "/zones/"+id(zone)+"/dns_records?name="+url.QueryEscape(name), 100)
	if err != nil {
		return nil, explain(err, RightDNS)
	}
	return r, nil
}

func (c *Client) SaveRecord(ctx context.Context, zone string, r Record) (out Record, err error) {
	path, method := "/zones/"+id(zone)+"/dns_records", http.MethodPost
	if r.ID != "" {
		path, method = path+"/"+id(r.ID), http.MethodPatch
	}
	r.ID, r.Proxiable = "", false
	if r.TTL == 0 || r.Proxied {
		r.TTL = 1
	}
	if _, err = c.ask(ctx, method, path, r, &out); err != nil {
		return out, explain(err, RightDNS)
	}
	return out, nil
}

// Orange sends the visitors of a record through Cloudflare, or lets them come straight.
func (c *Client) Orange(ctx context.Context, zone, record string, on bool) error {
	if _, err := c.ask(ctx, http.MethodPatch, "/zones/"+id(zone)+"/dns_records/"+id(record), map[string]any{"proxied": on}, nil); err != nil {
		return explain(err, RightDNS)
	}
	return nil
}

func (c *Client) RemoveRecord(ctx context.Context, zone, record string) error {
	if _, err := c.ask(ctx, http.MethodDelete, "/zones/"+id(zone)+"/dns_records/"+id(record), nil, nil); err != nil && !Missing(err) {
		return explain(err, RightDNS)
	}
	return nil
}

// Settings

func (c *Client) Setting(ctx context.Context, zone, name string) (string, error) {
	var s struct {
		Value any `json:"value"`
	}
	if _, err := c.ask(ctx, http.MethodGet, "/zones/"+id(zone)+"/settings/"+id(name), nil, &s); err != nil {
		return "", explain(err, RightSettings)
	}
	v, _ := s.Value.(string)
	return v, nil
}

func (c *Client) SetSetting(ctx context.Context, zone, name, value string) error {
	if _, err := c.ask(ctx, http.MethodPatch, "/zones/"+id(zone)+"/settings/"+id(name), map[string]string{"value": value}, nil); err != nil {
		return explain(err, RightSettings)
	}
	return nil
}

// Purge empties the store of Cloudflare: single addresses, whole names, or everything when both are empty.
func (c *Client) Purge(ctx context.Context, zone string, files, hosts []string) error {
	send := func(what map[string]any) error {
		if _, err := c.ask(ctx, http.MethodPost, "/zones/"+id(zone)+"/purge_cache", what, nil); err != nil {
			return explain(err, RightPurge)
		}
		return nil
	}
	if len(files)+len(hosts) == 0 {
		return send(map[string]any{"purge_everything": true})
	}
	for _, w := range []struct {
		kind string
		list []string
	}{{"files", files}, {"hosts", hosts}} {
		for part := range slices.Chunk(w.list, 30) {
			if err := send(map[string]any{w.kind: part}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Rules for the store

const cachePhase = "http_request_cache_settings"

type Rule struct {
	ID          string         `json:"id,omitempty"`
	Ref         string         `json:"ref,omitempty"` // our own mark
	Description string         `json:"description"`
	Expression  string         `json:"expression"`
	Action      string         `json:"action"`
	Parameters  map[string]any `json:"action_parameters,omitempty"`
	Enabled     bool           `json:"enabled"`
}

type ruleset struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Phase string `json:"phase,omitempty"`
	Rules []Rule `json:"rules"`
}

// CacheRules brings the rules whose mark starts with mark into the wanted state. Rules of others stay as they are.
func (c *Client) CacheRules(ctx context.Context, zone, mark string, want []Rule) error {
	base := "/zones/" + id(zone) + "/rulesets"
	var have ruleset
	_, err := c.ask(ctx, http.MethodGet, base+"/phases/"+cachePhase+"/entrypoint", nil, &have)
	if Missing(err) {
		if len(want) == 0 {
			return nil
		}
		if _, err := c.ask(ctx, http.MethodPost, base, ruleset{Name: "default", Kind: "zone", Phase: cachePhase, Rules: want}, nil); err != nil {
			return explain(err, RightCache)
		}
		return nil
	}
	if err != nil {
		return explain(err, RightCache)
	}
	at := base + "/" + id(have.ID) + "/rules"
	done := map[string]bool{}
	for _, r := range have.Rules {
		if !strings.HasPrefix(r.Ref, mark) {
			continue
		}
		i := slices.IndexFunc(want, func(w Rule) bool { return w.Ref == r.Ref })
		if i < 0 || done[r.Ref] {
			if _, err := c.ask(ctx, http.MethodDelete, at+"/"+id(r.ID), nil, nil); err != nil && !Missing(err) {
				return explain(err, RightCache)
			}
			continue
		}
		done[r.Ref] = true
		if !same(r, want[i]) {
			if _, err := c.ask(ctx, http.MethodPatch, at+"/"+id(r.ID), want[i], nil); err != nil {
				return explain(err, RightCache)
			}
		}
	}
	for _, w := range want {
		if !done[w.Ref] {
			if _, err := c.ask(ctx, http.MethodPost, at, w, nil); err != nil {
				return explain(err, RightCache)
			}
		}
	}
	return nil
}

func same(a, b Rule) bool {
	x, _ := json.Marshal(a.Parameters)
	y, _ := json.Marshal(b.Parameters)
	return a.Expression == b.Expression && a.Description == b.Description && a.Action == b.Action && a.Enabled == b.Enabled && bytes.Equal(x, y)
}

// Tunnels

type Tunnel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // healthy, degraded, down, inactive
}

func (c *Client) Tunnel(ctx context.Context, account, tunnel string) (t Tunnel, err error) {
	if _, err = c.ask(ctx, http.MethodGet, "/accounts/"+id(account)+"/cfd_tunnel/"+id(tunnel), nil, &t); err != nil {
		if Missing(err) {
			return t, core.ErrNotFound
		}
		return t, explain(err, RightTunnel)
	}
	return t, nil
}

func (c *Client) MakeTunnel(ctx context.Context, account, name string) (t Tunnel, err error) {
	if _, err = c.ask(ctx, http.MethodPost, "/accounts/"+id(account)+"/cfd_tunnel", map[string]string{"name": name, "config_src": "cloudflare"}, &t); err != nil {
		return t, explain(err, RightTunnel)
	}
	return t, nil
}

func (c *Client) TunnelToken(ctx context.Context, account, tunnel string) (t string, err error) {
	if _, err = c.ask(ctx, http.MethodGet, "/accounts/"+id(account)+"/cfd_tunnel/"+id(tunnel)+"/token", nil, &t); err != nil {
		return "", explain(err, RightTunnel)
	}
	return t, nil
}

// LeadTunnel says which names come through a tunnel. Every one ends at service.
func (c *Client) LeadTunnel(ctx context.Context, account, tunnel string, names []string, service string) error {
	in := []map[string]any{}
	for _, n := range names {
		in = append(in, map[string]any{"hostname": n, "service": service})
	}
	in = append(in, map[string]any{"service": "http_status:404"})
	if _, err := c.ask(ctx, http.MethodPut, "/accounts/"+id(account)+"/cfd_tunnel/"+id(tunnel)+"/configurations", map[string]any{"config": map[string]any{"ingress": in}}, nil); err != nil {
		return explain(err, RightTunnel)
	}
	return nil
}

func (c *Client) RemoveTunnel(ctx context.Context, account, tunnel string) error {
	at := "/accounts/" + id(account) + "/cfd_tunnel/" + id(tunnel)
	if _, err := c.ask(ctx, http.MethodDelete, at+"/connections", nil, nil); err != nil && !Missing(err) {
		return explain(err, RightTunnel)
	}
	if _, err := c.ask(ctx, http.MethodDelete, at, nil, nil); err != nil && !Missing(err) {
		return explain(err, RightTunnel)
	}
	return nil
}

// Load balancing. This is a paid option of Cloudflare. The panel shows and changes what is there.

type Origin struct {
	Name    string  `json:"name"`
	Address string  `json:"address"`
	Enabled bool    `json:"enabled"`
	Weight  float64 `json:"weight"`
}

type Pool struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Enabled bool             `json:"enabled"`
	Healthy *bool            `json:"healthy"`
	Raw     []map[string]any `json:"origins"` // with all that others set there
}

func (p Pool) Origins() []Origin {
	out := []Origin{}
	for _, r := range p.Raw {
		o := Origin{Weight: 1, Enabled: true}
		b, _ := json.Marshal(r)
		_ = json.Unmarshal(b, &o)
		out = append(out, o)
	}
	return out
}

type Balancer struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Proxied  bool     `json:"proxied"`
	Pools    []string `json:"default_pools"`
	Fallback string   `json:"fallback_pool"`
}

func (c *Client) Pools(ctx context.Context, account string) ([]Pool, error) {
	p := []Pool{}
	if _, err := c.ask(ctx, http.MethodGet, "/accounts/"+id(account)+"/load_balancers/pools", nil, &p); err != nil {
		return nil, explain(err, RightBalance)
	}
	return p, nil
}

func (c *Client) Balancers(ctx context.Context, zone string) ([]Balancer, error) {
	b := []Balancer{}
	if _, err := c.ask(ctx, http.MethodGet, "/zones/"+id(zone)+"/load_balancers", nil, &b); err != nil {
		return nil, explain(err, RightBalance)
	}
	return b, nil
}

// ChangeOrigin switches one target of a pool on or off, or changes its weight. All else in the pool stays.
func (c *Client) ChangeOrigin(ctx context.Context, account string, p Pool, name string, on bool, weight float64) error {
	i := slices.IndexFunc(p.Raw, func(o map[string]any) bool { return o["name"] == name })
	if i < 0 {
		return core.ErrNotFound
	}
	p.Raw[i]["enabled"], p.Raw[i]["weight"] = on, weight
	if _, err := c.ask(ctx, http.MethodPatch, "/accounts/"+id(account)+"/load_balancers/pools/"+id(p.ID), map[string]any{"origins": p.Raw}, nil); err != nil {
		return explain(err, RightBalance)
	}
	return nil
}

func (c *Client) SwitchBalancer(ctx context.Context, zone, balancer string, on bool) error {
	if _, err := c.ask(ctx, http.MethodPatch, "/zones/"+id(zone)+"/load_balancers/"+id(balancer), map[string]any{"enabled": on}, nil); err != nil {
		return explain(err, RightBalance)
	}
	return nil
}
