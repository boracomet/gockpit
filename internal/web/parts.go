package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// Which address belongs to which part of the panel. This is the only list of its kind. Pages, forms, the command line, the
// terminal view and the tools for AI programs all come through Server.in, and that asks here. An address that is missing
// stays closed for everybody who works in the account of somebody else, and a test complains about it.

type class struct {
	parts []string // one of them is enough. None: everybody who is signed in
	wide  bool     // about the whole account, so nothing for somebody who looks after single websites
	self  bool     // about the person at the keyboard, not about the account they work in
	owner bool     // only for the owner of the account, for nobody of the team
	free  bool     // even for somebody who changes nothing
	kept  bool     // the owner has it whatever the package leaves out
	acts  bool     // a page with nothing to read, only good for those who may change something
	whole bool     // for those who have every part of an account
	shop  bool     // also with an app password that is only for orders
}

func in(parts ...string) class   { return class{parts: parts} }
func wide(parts ...string) class { return class{parts: parts, wide: true} }
func (c class) form() class      { c.acts = true; return c }
func (c class) sells() class     { c.shop = true; return c }

// siteParts are the parts that have a page below a website.
var siteParts = []string{panel.PartSites, panel.PartFiles, panel.PartTerminal, panel.PartGit, panel.PartBackups, panel.PartStats}

var classes = classify([]struct {
	class
	routes string
}{
	// What these show is cut down to what somebody may see, in the panel.
	{in(), `GET / GET /search GET /tasks GET /tasks/:id POST /tasks/:id/stop GET /activity`},
	{class{free: true}, `POST /logout`},

	{class{self: true}, `GET /account POST /account/look POST /account/password GET /account/second POST /account/sessions/end
		POST /account/2fa/start POST /account/2fa/confirm POST /account/2fa/stop POST /account/2fa/codes
		POST /account/passkeys/start POST /account/passkeys POST /account/passkeys/:id POST /account/passkeys/:id/remove
		POST /account/google POST /account/google/remove POST /account/tokens POST /account/tokens/:id/remove`},
	{class{self: true, parts: []string{panel.PartAI}}, `GET /ai POST /ai`},

	{class{owner: true}, `GET /extensions POST /extensions POST /extensions/:id POST /extensions/:id/secret POST /extensions/:id/remove GET /extensions/:id/open GET /extensions/:id GET /sites/:id/extensions/:extension
		GET /team POST /team GET /team/:id POST /team/:id POST /team/:id/pause POST /team/:id/invite POST /team/:id/remove
		GET /notices POST /notices POST /notices/:id POST /notices/:id/remove POST /notices/:id/try POST /notices/:id/secret
		GET /signin POST /signin/addresses GET /signin/:id POST /signin/:id/check POST /signin/:id/remove POST /signin/:id/google
		POST /signin/:id/google/off POST /signin/duty POST /signin/customers POST /signin/brand GET /signin/logo PUT /signin/logo
		POST /signin/logo/remove
		GET /plans POST /plans POST /plans/:id POST /plans/:id/remove
		POST /customers/:id/extra POST /customers/:id/addresses POST /customers/:id/second/remove POST /customers/:id/invite POST /customers/:id/link POST /customers/:id/terminal
		GET /servers/:id/terminal GET /servers/:id/terminal/open POST /servers/:id/terminal POST /servers/:id/terminal/passkey
		GET /backups/panel/file POST /backups/panel POST /backups/panel/password POST /backups/all POST /backups/standard
		POST /servers POST /servers/:id/token POST /servers/:id/remove POST /servers/:id/hostname
		GET /settings POST /settings POST /settings/post
		GET /vpn POST /vpn/make POST /vpn/drop POST /vpn/devices POST /vpn/devices/remove POST /vpn/own POST /vpn/at
		POST /vpn/close POST /vpn/keep POST /vpn/open`},

	{in(siteParts...), `GET /sites GET /sites/:id`},
	{in(panel.PartSites, panel.PartGit, panel.PartBackups), `POST /sites/:id`},
	{in(panel.PartSites), `GET /sites/:id/settings GET /sites/:id/domains GET /sites/:id/ssl GET /sites/:id/security GET /sites/:id/speed
		POST /sites/:id/redirects POST /sites/:id/logins POST /sites/:id/folders POST /sites/:id/do/:what POST /sites/:id/image POST /sites/:id/compose
		POST /sites/:id/certificate POST /sites/:id/certificate/own POST /sites/:id/test POST /sites/:id/test/end
		GET /sites/:id/gate POST /sites/:id/gate POST /sites/:id/gate/rules POST /sites/:id/gate/ready POST /sites/:id/gate/do/:what
		GET /sites/:id/rules POST /sites/:id/rules/ready POST /sites/:id/rules/header POST /sites/:id/rules/keep POST /sites/:id/rules/move
		POST /sites/:id/rules/files POST /sites/:id/rules/read POST /sites/:id/rules/do/:what
		GET /sites/:id/build GET /sites/:id/build/see/*file POST /sites/:id/build POST /sites/:id/build/start POST /sites/:id/build/look
		POST /sites/:id/build/page POST /sites/:id/build/part POST /sites/:id/build/do/:what POST /sites/:id/build/publish
		GET /sites/:id/messages POST /sites/:id/messages/:message/remove
		POST /sites/:id/watch POST /sites/:id/watch/now GET /sites/:id/doctor POST /sites/:id/doctor`},
	{in(panel.PartSites, panel.PartStats), `GET /sites/:id/watch`},
	{wide(panel.PartSites), `POST /sites POST /sites/:id/remove PUT /takeover/put POST /takeover/read POST /takeover POST /takeover/forget`},
	{wide(panel.PartSites).form(), `GET /sites/new GET /sites/:id/remove GET /takeover`},
	{in(panel.PartSites), `GET /apps/mine GET /apps/:id GET /apps/:id/log GET /apps/:id/plugins GET /apps/:id/safety POST /apps/:id/update
		POST /apps/:id/save POST /apps/:id/back POST /apps/:id/forget POST /apps/:id/auto POST /apps/:id/password POST /apps/:id/login
		POST /apps/:id/parts POST /apps/:id/fix POST /apps/:id/mode`},
	{wide(panel.PartSites), `GET /apps POST /apps POST /apps/find POST /apps/:id/copy POST /apps/:id/live POST /apps/:id/remove`},
	{wide(panel.PartSites).form(), `GET /apps/new/:name`},
	{in(panel.PartTerminal), `POST /sites/:id/run`},
	{in(panel.PartTerminal).form(), `GET /sites/:id/terminal GET /sites/:id/terminal/open`},
	{wide(panel.PartTerminal).form(), `GET /terminal GET /terminal/open`},
	{in(panel.PartGit), `GET /sites/:id/deploy POST /sites/:id/deploy`},
	// The panel asks once more what is in a backup: one of a single website, or everything.
	{in(panel.PartBackups), `GET /sites/:id/backups POST /backups GET /backups/of/:vault/:place/:snap GET /backups/of/:vault/:place/:snap/get
		POST /backups/of/:vault/:place/:snap/restore POST /backups/of/:vault/:place/:snap/remove`},
	{wide(panel.PartBackups), `GET /backups POST /backups/plan POST /backups/look GET /backups/places POST /backups/places
		POST /backups/places/:id POST /backups/places/:id/test POST /backups/places/:id/remove`},
	{class{wide: true, whole: true}, `GET /import PUT /import/file PUT /import/dump POST /import/fetch POST /import/again POST /import/start POST /import/drop`},
	{in(panel.PartStats), `GET /sites/:id/logs GET /sites/:id/stats`},
	{class{parts: []string{panel.PartStats}, kept: true}, `GET /account/usage`},
	{in(panel.PartFiles), `GET /files GET /files/places GET /files/tree GET /files/size GET /files/info GET /files/find GET /files/bin GET /files/peek GET /files/edit
		GET /files/get GET /files/all GET /files/view GET /files/part PUT /files/part PUT /files/put POST /files/upload POST /files/:op`},
	{class{parts: []string{panel.PartFiles}, free: true}, `POST /files/all`}, // names of files that do not fit into an address, nothing changes
	{wide(panel.PartFiles), `GET /scan POST /scan POST /scan/:what`},

	{in(panel.PartDatabases), `GET /databases POST /databases GET /databases/:id POST /databases/:id/password POST /databases/:id/remove
		POST /databases/:id/users POST /databases/:id/users/access POST /databases/:id/users/remove
		POST /databases/:id/query POST /databases/:id/open GET /databases/:id/export PUT /databases/:id/import`},
	{wide(panel.PartDatabases), `POST /databases/cache`},
	{in(panel.PartCron), `GET /cron POST /cron POST /cron/:id/run POST /cron/:id/remove`},
	{in(panel.PartMail), `GET /mail GET /mail/:id POST /mail/:id/boxes POST /mail/:id/boxes/:box/remove POST /mail/:id/aliases
		POST /mail/:id/aliases/:alias/remove POST /mail/:id/records GET /mail/:id/setup GET /mail/:id/dns POST /mail/:id/certificate
		GET /mail/:id/spam POST /mail/:id/spam GET /mail/:id/trace GET /mail/:id/ways POST /mail/:id/import
		GET /mail/:id/lists POST /mail/:id/lists GET /mail/:id/lists/:name POST /mail/:id/lists/:name POST /mail/:id/lists/:name/people
		POST /mail/:id/lists/:name/remove
		GET /mail/:id/boxes/:box POST /mail/:id/boxes/:box/size POST /mail/:id/boxes/:box/password
		POST /mail/:id/boxes/:box/away POST /mail/:id/boxes/:box/spam POST /mail/:id/boxes/:box/filters POST /mail/:id/boxes/:box/filters/remove
		POST /mail/:id/boxes/:box/fetch POST /mail/:id/boxes/:box/empty`},
	{in(panel.PartMail).form(), `GET /mail/:id/boxes/:box/open`}, // whoever reads the letters can write some too
	{wide(panel.PartMail), `POST /mail POST /mail/:id/remove POST /mail/:id/ways POST /mail/:id/copy POST /mail/:id/out`},
	{in(panel.PartDNS), `GET /dns GET /dns/:id GET /dns/:id/file POST /dns/:id/records POST /dns/:id/records/:record/remove POST /dns/:id/dnssec
		POST /dns/:id/times POST /dns/:id/import`},
	{in(panel.PartDNS).form(), `GET /dns/:id/import`},
	{wide(panel.PartDNS), `POST /dns POST /dns/:id/remove GET /dns/template POST /dns/template POST /dns/template/lines/:record/remove
		POST /dns/template/reset`},
	{wide(panel.PartCloud), `GET /cloudflare POST /cloudflare POST /cloudflare/settings POST /cloudflare/remove GET /cloudflare/:zone
		POST /cloudflare/:zone/records POST /cloudflare/:zone/records/:record/remove POST /cloudflare/:zone/records/:record/orange
		POST /cloudflare/:zone/set/:what POST /cloudflare/:zone/purge POST /cloudflare/:zone/origins
		POST /cloudflare/:zone/balancers/:balancer
		GET /sites/:id/cloudflare POST /sites/:id/cloudflare POST /sites/:id/cloudflare/point`},
	{wide(panel.PartFTP, panel.PartSSH), `GET /access`},
	{wide(panel.PartFTP), `POST /access/ftp POST /access/ftp/:id/remove`},
	{wide(panel.PartSSH), `POST /access/password POST /access/keys POST /access/keys/:id/remove`},

	{wide(panel.PartCustomers), `GET /customers POST /customers GET /customers/:id POST /customers/:id POST /customers/:id/traffic
		POST /customers/:id/pause POST /customers/:id/remove POST /customers/:id/enter POST /customers/:id/move POST /customers/:id/move/clear
		GET /backups/gone/:vault POST /backups/gone/:vault/erase POST /import/give`},
	{wide(panel.PartCustomers).sells(), `GET /orders GET /orders/choices POST /orders GET /orders/:order POST /orders/:order POST /orders/:order/extra
		POST /orders/:order/pause POST /orders/:order/remove`},
	{class{owner: true, shop: true}, `POST /orders/:order/link`},
	{class{owner: true}, `POST /orders/shops`},
	{wide(panel.PartCustomers), `POST /orders/adopt GET /orders/module/:kit`},
	{wide(panel.PartServer), `GET /servers GET /servers/:id GET /servers/:id/queue POST /servers/:id/queue/:what GET /servers/:id/updates
		POST /servers/:id/updates/:what POST /servers/:id/reboot POST /servers/:id/services/:name/:what POST /servers/:id/web POST /software/:name/remove POST /tools
		GET /software POST /software/:name GET /security POST /security POST /security/confirm POST /security/:what POST /scan/nights
		GET /doctor POST /doctor POST /doctor/aside GET /servers/:id/load POST /servers/:id/levels POST /servers/:id/http3
		GET /servers/:id/mail POST /servers/:id/mail POST /servers/:id/out GET /servers/:id/sending POST /servers/:id/sending/release
		POST /servers/:id/sending/limit GET /servers/:id/trace
		GET /dns/second POST /dns/second POST /dns/second/:id/key POST /dns/second/:id/use POST /dns/second/:id/remove`},
})

func classify(all []struct {
	class
	routes string
}) map[string]class {
	out := map[string]class{}
	for _, x := range all {
		f := strings.Fields(x.routes)
		for i := 0; i+1 < len(f); i += 2 {
			key := f[i] + " " + f[i+1]
			if _, twice := out[key]; twice || f[i+1][0] != '/' {
				panic("classes: " + key)
			}
			out[key] = x.class
		}
	}
	return out
}

// open tells whether somebody may use the addresses of a class.
func (c class) open(u *panel.User) bool {
	if u.Scope != "" && !c.shop {
		return false
	}
	if u.Mate != nil && (c.owner || c.self && u.By != nil || c.wide && u.Mate.Rights.Only) {
		return false
	}
	if c.whole && !u.Everything() {
		return false
	}
	if u.Mate == nil && c.kept {
		return true
	}
	return len(c.parts) == 0 || slices.ContainsFunc(c.parts, u.May)
}

// may tells whether somebody can send such a request to the addresses of a class. For their own things they come as
// themselves, and those they may change even when they only look at the account.
func (c class) may(u *panel.User, method string) bool {
	if !c.open(u) {
		return false
	}
	if c.self {
		u = u.Self()
	}
	return !u.ReadOnly || c.free || method == http.MethodGet && !(c.acts && u.Mate != nil)
}

// opens asks the same for an address as it stands in a link: /sites/12/backups.
func opens(u *panel.User, method, address string) bool {
	address, _, _ = strings.Cut(address, "?")
	c, ok := classes[method+" "+address]
	if !ok {
		c, ok = classOf(method, strings.Split(address, "/"))
	}
	return ok && c.may(u, method) || !ok && u.Scope == "" && u.Mate == nil && (method == http.MethodGet || !u.ReadOnly)
}

func classOf(method string, want []string) (found class, ok bool) {
	best := -1
	for key, c := range classes {
		m, route, _ := strings.Cut(key, " ")
		have := strings.Split(route, "/")
		if m != method || len(have) != len(want) {
			continue
		}
		same := 0
		for i := range have {
			same <<= 1
			if have[i] == want[i] {
				same++
			} else if !strings.HasPrefix(have[i], ":") {
				same = -1
				break
			}
		}
		if same > best {
			best, found, ok = same, c, true
		}
	}
	return found, ok
}

var errShop = &core.Error{Status: 403, Code: "shop", Msg: core.T("This app password is only for orders.", "Bu uygulama parolası yalnızca siparişler içindir.")}

// allowed is the one place that says whether somebody may use an address. It also says who they are there: a member of a
// team works in the account of the owner, except where it is about themself.
func allowed(u *panel.User, role, method, route string) (*panel.User, error) {
	c, known := classes[method+" "+route]
	if !known && u.Mate != nil {
		return u, panel.ErrPart
	}
	if u.Scope != "" && !c.shop {
		return u, errShop
	}
	if role == panel.Admin && u.Role != panel.Admin || role == panel.Reseller && u.Role == panel.Customer {
		return u, core.ErrDenied
	}
	if known && !c.open(u) {
		return u, u.Refusal(c.parts)
	}
	if !c.may(u, method) {
		return u, core.ErrDenied
	}
	if c.self {
		u = u.Self()
	}
	return u, nil
}

// whole tells whether somebody sees the account as such, not only single websites of it.
func whole(u *panel.User) bool { return u.Mate == nil || !u.Mate.Rights.Only }

// sites are the websites somebody may see, without what is only for those who change their settings.
func (r *req) sites(user int64) ([]panel.Site, error) {
	all, err := r.P.Sites(r.Request.Context(), r.U, user)
	for i := range all {
		all[i] = r.U.Show(all[i])
	}
	return all, err
}
