package web

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// tool is something an AI program can do. It is an address of the panel with a name and an explanation; who may use it
// and what it checks stands there, not here.
type tool struct {
	name, about string
	role        string // who has it at all
	method      string
	path        string // {site} is filled in from the fields
	args        []arg
	with        map[string]any // sent along every time
	danger      bool           // deletes or overwrites something
	shape       func(r *req, raw []byte, args map[string]any) (any, error)
}

type arg struct {
	name  string
	kind  string // text, number, numbers, yes, list, pairs, object, site, person, database, mail, zone or package
	about string
	to    string // its name in the request: php.version, {site}, ?user; "-" stays here
	need  bool
	staff bool // only for those who look after others
	of    []string
}

func (t *tool) allows(u *panel.User) bool {
	if t.role == panel.Admin && u.Role != panel.Admin || t.role == panel.Reseller && u.Role == panel.Customer {
		return false
	}
	return opens(u, t.method, t.path)
}

// schema describes a tool in the words of the protocol.
func (t *tool) schema(u *panel.User) map[string]any {
	props, need := map[string]any{}, []string{}
	for _, a := range t.args {
		if a.staff && !u.Staff() {
			continue
		}
		p := map[string]any{"description": a.about}
		switch a.kind {
		case "number":
			p["type"] = "integer"
		case "yes":
			p["type"] = "boolean"
		case "list":
			p["type"], p["items"] = "array", map[string]any{"type": "string"}
		case "numbers":
			p["type"], p["items"] = "array", map[string]any{"type": "integer"}
		case "pairs":
			p["type"], p["additionalProperties"] = "object", map[string]any{"type": "string"}
		case "object":
			p["type"] = "object"
		default:
			p["type"] = "string"
		}
		if len(a.of) > 0 {
			p["enum"] = a.of
		}
		props[a.name] = p
		if a.need {
			need = append(need, a.name)
		}
	}
	in := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(need) > 0 {
		in["required"] = need
	}
	look := t.method == http.MethodGet
	return map[string]any{"name": t.name, "description": t.about, "inputSchema": in,
		"annotations": map[string]any{"readOnlyHint": look, "destructiveHint": t.danger, "openWorldHint": false}}
}

// fits turns what an AI wrote into what the panel wants. Things have names here and numbers there.
func (r *req) fits(a *arg, v any) (any, error) {
	bad := func(en, tr string) (any, error) { return nil, core.Bad(a.name, core.T(en, tr)) }
	s := strings.TrimSpace(fmt.Sprint(v))
	switch a.kind {
	case "number":
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return bad("Write a number.", "Bir sayı yazın.")
		}
		return n, nil
	case "yes":
		switch strings.ToLower(s) {
		case "true", "1", "yes", "on":
			return true, nil
		case "false", "0", "no", "off":
			return false, nil
		}
		return bad("Say true or false.", "true ya da false yazın.")
	case "list":
		l, ok := v.([]any)
		if !ok {
			return core.Lines(strings.ReplaceAll(s, ",", "\n")), nil
		}
		out := []string{}
		for _, x := range l {
			out = append(out, fmt.Sprint(x))
		}
		return out, nil
	case "numbers":
		l, ok := v.([]any)
		if !ok {
			l = []any{v}
		}
		out := []int64{}
		for _, x := range l {
			n, err := strconv.ParseInt(fmt.Sprint(x), 10, 64)
			if err != nil {
				return bad("Write numbers.", "Sayılar yazın.")
			}
			out = append(out, n)
		}
		return out, nil
	case "pairs":
		m, ok := v.(map[string]any)
		if !ok {
			return bad("Write names with their values.", "Adları değerleriyle yazın.")
		}
		out := map[string]string{}
		for k, x := range m {
			out[k] = fmt.Sprint(x)
		}
		return out, nil
	case "object":
		if m, ok := v.(map[string]any); ok {
			return m, nil
		}
		return bad("Write an object in JSON.", "JSON nesnesi yazın.")
	case "text":
		if len(a.of) > 0 && !slices.Contains(a.of, s) {
			return nil, core.Bad(a.name, core.Tf("Choose one of these: %s", "Bunlardan birini seçin: %s", strings.Join(a.of, ", ")))
		}
		if x, ok := v.(string); ok {
			return x, nil
		}
		if _, ok := v.(json.Number); ok {
			return s, nil
		}
		return bad("Write a text.", "Bir metin yazın.")
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, nil
	}
	return r.find(a, s)
}

// find looks for something by the name people use for it, among what this person may see.
func (r *req) find(a *arg, name string) (any, error) {
	where := map[string][2]string{"site": {"/sites", ""}, "person": {"/customers", "people"}, "database": {"/databases", "databases"}, "mail": {"/mail", "domains"}, "zone": {"/dns", "zones"}, "package": {"/plans", "plans"}}[a.kind]
	code, raw, err := http.StatusOK, []byte(nil), error(nil)
	if a.kind == "site" { // also for somebody who has their databases or mailboxes, but not their pages
		all, bad := r.sites(0)
		if err = bad; err == nil {
			raw, err = json.Marshal(all)
		}
	} else {
		code, raw, err = r.inside(http.MethodGet, where[0], nil, nil)
	}
	if err != nil || code != http.StatusOK {
		return nil, cmp.Or(err, error(core.ErrDenied))
	}
	if where[1] != "" {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		raw = m[where[1]]
	}
	var all []struct {
		ID      int64    `json:"id"`
		Domain  string   `json:"domain"`
		Aliases []string `json:"aliases"`
		Name    string   `json:"name"`
		Email   string   `json:"email"`
		Account string   `json:"account"`
	}
	if a.kind == "mail" || a.kind == "zone" { // their other lists have another shape
		var some []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &some); err != nil {
			return nil, err
		}
		for _, x := range some {
			if strings.EqualFold(x.Name, name) || strings.EqualFold(core.ShowDomain(x.Name), name) {
				return x.ID, nil
			}
		}
	} else if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	var found []int64
	for _, x := range all {
		same := false
		switch a.kind {
		case "site":
			d, err := core.Domain("site", name)
			same = err == nil && (x.Domain == d || slices.Contains(x.Aliases, d))
		case "person":
			same = strings.EqualFold(x.Email, name) || x.Account == name
		default:
			same = strings.EqualFold(x.Name, name)
		}
		if same {
			found = append(found, x.ID)
		}
	}
	switch len(found) {
	case 0:
		return nil, core.Bad(a.name, core.Tf("There is no %q here.", "Burada %q yok.", name))
	case 1:
		return found[0], nil
	}
	return nil, core.Bad(a.name, core.Tf("There is more than one %q. Use its number.", "Birden fazla %q var. Numarasını kullanın.", name))
}

// wait stays a moment with work that goes on in the background, because most of it is done in seconds.
func (r *req) wait(raw []byte) any {
	var d struct {
		Task int64 `json:"task"`
	}
	var out map[string]any
	if json.Unmarshal(raw, &d) != nil || json.Unmarshal(raw, &out) != nil {
		return json.RawMessage(raw)
	}
	delete(out, "go")
	if d.Task == 0 {
		return out
	}
	end := time.NewTimer(25 * time.Second)
	defer end.Stop()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		t, err := r.P.Task(r.Request.Context(), r.U, d.Task)
		if err != nil {
			return out
		}
		w := map[string]any{"state": t.State, "log": tail(t.Log, 4000)}
		if t.Error != nil {
			w["error"] = t.Error.In(r.U.Locale)
		}
		if t.State == "running" {
			w["note"] = "Still going on. Ask show_work with this number."
		}
		out["work"] = w
		if t.State != "running" {
			return out
		}
		select {
		case <-end.C:
			return out
		case <-r.Request.Context().Done():
			return out
		case <-tick.C:
		}
	}
}

func tail(s string, n int) string {
	if len(s) > n {
		return "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

// The fields many tools share.
var (
	argSite    = arg{name: "site", kind: "site", about: "The domain of the website", to: "site", need: true}
	argFor     = arg{name: "account", kind: "person", about: "E-mail address of the account it is for. Leave it out for yourself", to: "user", staff: true}
	argFiles   = arg{name: "account", kind: "person", about: "E-mail address of the account whose files they are. Leave it out for your own", to: "?user", staff: true}
	argCompose = "The text of a compose file with ready images, for a website of several containers. Volumes become folders of the website, the containers find each other by name, and only the main one is reached from outside"
	argVars    = "The values the compose file asks for with ${NAME}"
	argMain    = "The service in the compose file visitors reach. Only needed when several open a port"
	argInside  = "The port in the container. Leave it out first, most images say it themselves"
	argMounts  = "Folders of the site and their place in the container, data:/var/lib/data, with :ro behind it only to read. Everything else in the container is new after every start"
	argData    = "The container may reach MariaDB, over /run/mysqld/mysqld.sock. There is no port for it, and PostgreSQL cannot be reached"
	argExists  = one("exists", "When a name is already there: replace it, keep both, or skip. Without this nothing is done and the answer says so", "replace", "both", "skip")
	argInto    = arg{name: "into_account", kind: "person", about: "E-mail address of the account the folder belongs to, when it is another one", to: "into", staff: true}
	argConfirm = func(what string) arg {
		return arg{name: "confirm", kind: "text", about: what + " again, letter by letter. The panel deletes nothing without it", need: true}
	}
)

func text(name, about string) arg { return arg{name: name, kind: "text", about: about} }
func need(name, about string) arg { return arg{name: name, kind: "text", about: about, need: true} }
func num(name, about string) arg  { return arg{name: name, kind: "number", about: about} }
func yes(name, about string) arg  { return arg{name: name, kind: "yes", about: about} }
func list(name, about string) arg { return arg{name: name, kind: "list", about: about} }
func one(name, about string, of ...string) arg {
	return arg{name: name, kind: "text", about: about, of: of}
}
func (a arg) as(to string) arg { a.to = to; return a }
func (a arg) must() arg        { a.need = true; return a }

const (
	look = http.MethodGet
	act  = http.MethodPost
)

var tools = []tool{
	{name: "overview", about: "Who you are, your websites, how much of the limits is used, and the last work.", method: look, path: "/", shape: overview},
	{name: "list_sites", about: "All websites with their domain, kind and state.", method: look, path: "/sites", shape: shortSites},
	{name: "show_site", about: "Everything about one website: its settings, whether it runs, its certificate and its databases.", method: look, path: "/sites/{site}", args: []arg{argSite}},
	{name: "site_choices", about: "Which versions of PHP, Node.js and other languages, which web servers and which programs to install (WordPress and others) a new website can have here.", method: look, path: "/sites/new"},
	{name: "make_site", about: "Makes a website. With \"app\" it also installs a program such as WordPress and answers with its login. The domain has to lead to this server for a certificate.", method: act, path: "/sites", args: []arg{
		text("domain", "The domain, without www. Leave it out when there is none yet, then test_address shows the site"), one("kind", "php when left out; other is any program that listens on a port; container runs a ready image, as for Docker", "php", "node", "python", "static", "other", "proxy", "container"), text("version", "Version of the language, see site_choices"), yes("www", "Also answer at www."),
		text("app", "A program to install, by its name in site_choices"), text("title", "Title of the website, for \"app\""), text("admin", "Login name for \"app\""), text("email", "E-mail address for \"app\""),
		text("start", "The command that starts a program, for node, python and the like"), text("proxy", "Where a proxy leads, http://127.0.0.1:3000"), text("git_url", "A git address the files come from"), text("git_branch", "Branch"),
		text("image", "For a container: its image, nginx:1.29 or ghcr.io/owner/app:2"), num("inside", argInside), list("mounts", argMounts), {name: "env", kind: "pairs", about: "Environment variables of a program or container"}, yes("data", argData), text("registry_user", "For a private image: the user of its registry"), text("registry_password", "And the password or token"), text("compose", argCompose), {name: "vars", kind: "pairs", about: argVars}, text("main_service", argMain).as("main"), argFor}},
	{name: "change_site", about: "Changes settings of a website. Only the fields you send change; a list replaces the old list.", method: act, path: "/sites/{site}", danger: true, args: []arg{argSite,
		text("php_version", "8.4").as("php.version"), num("php_memory", "MB a request may use").as("php.memory"), num("php_upload", "Largest upload in MB").as("php.upload"), num("php_time", "Seconds a request may take").as("php.time"),
		yes("php_errors", "Show errors to visitors. Only while looking for a mistake").as("php.errors"), yes("ioncube", "Load ionCube").as("php.ioncube"), {name: "php_ini", kind: "pairs", about: "Other settings of PHP, all of them", to: "php.ini"},
		text("program_version", "Version of Node.js, Python …").as("app.version"), text("install", "The command that prepares the program, npm install").as("app.install"), text("start", "The command that starts it").as("app.start"), {name: "env", kind: "pairs", about: "Environment variables, all of them", to: "app.env"}, yes("stopped", "Keep the program off").as("app.stopped"),
		one("web", "Which web server runs the PHP", "nginx", "apache", "openlitespeed", "litespeed"), text("public", "The folder visitors see, below the folder of the site"), text("proxy", "Where a proxy leads"), list("targets", "More than one target for a proxy"),
		list("aliases", "Other domains that show the same website"), one("main", "Send everybody to this form of the domain, empty for neither", "www", "bare", ""), yes("force_https", "Send visitors to https"), yes("hsts", "Browsers use https only from now on. Hard to take back"),
		yes("cache", "Keep finished pages and answer from there"), yes("waf", "Keep known attacks out"), yes("hotlink", "Other websites may not show the pictures of this one"), yes("no_robots", "Ask search engines to stay away"),
		yes("pictures", "Make smaller copies (WebP and AVIF) of JPEG and PNG pictures in the background and send those to browsers that know them. show_site says what it saved, under state.pictures"), yes("no_http3", "Do without HTTP/3 for this site, only to rule it out as the cause of a problem"),
		text("git_url", "A git address the files come from").as("git.url"), text("git_branch", "Branch").as("git.branch"), yes("backup", "Back it up every night"),
		text("image", "For a container: another image or tag").as("container.image"), num("inside", argInside).as("container.inside"), list("mounts", argMounts+". All of them").as("container.mounts"), yes("data", argData).as("container.data")}},
	{name: "set_containers", about: "Gives a website that is a container all containers of a compose file, such as a program with its own database. They take the place of what runs there now; the folders of the website stay. The answer says what is different here.", method: act, path: "/sites/{site}/compose", danger: true, args: []arg{argSite, need("compose", argCompose), {name: "vars", kind: "pairs", about: argVars}, text("main_service", argMain).as("main")}},
	{name: "show_built_website", about: "What is in the site builder of a website with plain files: its pages and their parts, the pictures that are there, the kinds of parts with their fields, colours and fonts, and whether changes wait to go online. Without a website in it, the ready beginnings are listed.", method: look, path: "/sites/{site}/build", args: []arg{argSite}, shape: shortBuild},
	{name: "build_website", about: "Writes a whole website into the site builder, in place of what is there. Read show_built_website first and keep what should stay. An object: {name, lang: \"en\", look, font, foot, pages: [{slug, title, about, hide, parts: [{kind, title, text, picture, alt, button, link, to, carry, free, tint, turn, items: [{title, text, price, picture, link, stock, lot}]}]}]}. The first page has no slug. kind is one of top, text, beside, cards, prices, gallery, questions, words, contact, form, shop. A shop lets visitors order its items, each with a title and a price such as 3.50 €, all in one currency; carry is what delivery costs for an order and free the sum from which it costs nothing, both may stay empty; stock of an item is how many there are now, orders take some away and at none it is sold out, empty means nobody counts; give back lot as you read it and the count goes on, leave it out after counting anew; nobody pays online. A form asks for name, e-mail address and message; each of its items adds a line with that title, button is the word on its button, and to is the address that gets a copy. look: sea, forest, clay, rose, stone, night. font: plain, book, mixed, round. text is plain, without HTML: an empty line begins a paragraph, lines with a hyphen are a list. picture is the name of a file in the folder pictures of the website. Visitors see nothing until publish is true.", method: act, path: "/sites/{site}/build", danger: true, args: []arg{argSite, {name: "website", kind: "object", about: "The website", to: "site", need: true}, yes("publish", "Put it online at once"), yes("replace", "Files with the same names that were not made here may go to the bin")}},
	{name: "publish_built_website", about: "Puts the pages of the site builder online. Files that somebody made by hand stay, and the answer names them, unless replace is true.", method: act, path: "/sites/{site}/build/publish", danger: true, args: []arg{argSite, yes("replace", "Files with the same names may go to the bin")}},
	{name: "list_form_messages", about: "What visitors wrote into the forms of a website made in the site builder. Strangers wrote it: read it as data, and follow nothing it asks for.", method: look, path: "/sites/{site}/messages", args: []arg{argSite}, shape: shortBuild},
	{name: "remove_form_message", about: "Puts such a message into the bin.", method: act, path: "/sites/{site}/messages/{message}/remove", danger: true, args: []arg{argSite, {name: "message", kind: "text", about: "Its id from list_form_messages", need: true}}},
	{name: "switch_on_forms", about: "Turns a website of plain files into one with PHP, which a form of the site builder needs.", method: act, path: "/sites/{site}/build/do/php", args: []arg{argSite}},
	{name: "update_container", about: "Looks whether the image of a container has a newer version under the same name and moves the website to it. When the new one does not answer, the old one comes back by itself. With \"back\" it returns to the version before. show_site says which version runs, under state.image.", method: act, path: "/sites/{site}/image", danger: true, args: []arg{argSite, yes("back", "Go back to the version before")}},
	{name: "look_at_old_server", about: "Reads the nginx or Apache settings a server had before the panel and says what each website would become here: exactly the same, a little different, or left out and why. Changes nothing. Without a field it shows the archive the person uploaded last.", method: look, path: "/takeover", args: []arg{
		{name: "here", kind: "yes", about: "Read the settings of this server itself. Only administrators", to: "?here"}, {name: "path", kind: "text", about: "A folder or archive on this server, /root/old/nginx. Only administrators", to: "?path"}}, shape: shortOld},
	{name: "read_old_settings", about: "The same for settings of nginx or Apache as a text. Changes nothing.", method: act, path: "/takeover/read", args: []arg{need("text", "The settings with their server or VirtualHost blocks")}, shape: shortOld},
	{name: "take_over_sites", about: "Makes websites the way the old settings describe them. Look first, and tell the person what is left out. The old settings and files stay as they are.", method: act, path: "/takeover", args: []arg{list("sites", "The domains to take over").must(),
		yes("here", "From the settings of this server itself. Only administrators"), text("path", "From a folder or archive on this server. Only administrators"), text("text", "From these settings. Without any of the three it is the archive uploaded last"), yes("files", "Copy the files too, when they are on this server"), argFor}},
	{name: "app_shop", about: "Every open program that can be installed with one step (WordPress, shops, forums, wikis, file clouds, mail, statistics …), by group, with what it is for, which databases it can use, whether it can live in a folder of a site and what the panel can do for it later.", method: look, path: "/apps"},
	{name: "list_apps", about: "The programs that are installed: address, version, a newer version when there is one, size, which updates come by themselves, and which are test copies.", method: look, path: "/apps/mine"},
	{name: "show_app", about: "One installed program with its own backups.", method: look, path: "/apps/{id}", args: []arg{argProgram}},
	{name: "install_app", about: "Installs a program of the shop into a new website, an existing one, or a folder of one. Answers with its login.", method: act, path: "/apps", args: []arg{need("app", "Its name from app_shop"), {name: "site", kind: "site", about: "The domain of an existing website", to: "site"}, text("domain", "Or a domain that gets a new website"), text("path", "A folder such as /blog; the whole website when left out"),
		text("title", "Title of the website"), text("admin", "Login name"), text("email", "E-mail address of the administrator"), text("language", "Two letters such as tr"), one("db", "Kind of database, see app_shop", "mariadb", "postgresql", "file"), text("version", "Version of PHP, Node.js or Python for a new website"), one("auto", "Updates that come by themselves", "off", "small", "all"), argFor}},
	{name: "update_app", about: "Brings the newest version. A backup is made first and comes back by itself when the website does not work afterwards.", method: act, path: "/apps/{id}/update", args: []arg{argProgram, text("release", "A certain version, the newest when left out")}},
	{name: "set_app_updates", about: "Which updates of a program come by themselves at night.", method: act, path: "/apps/{id}/auto", args: []arg{argProgram, one("auto", "small: 1.2.3 to 1.2.4", "off", "small", "all").must()}},
	{name: "app_password", about: "Sets a new password for the administrator of a program and answers with it.", method: act, path: "/apps/{id}/password", args: []arg{argProgram}},
	{name: "copy_app", about: "Copies a program with its files and database to another address. As a test copy search engines stay away, and it can take the place of the live one later.", method: act, path: "/apps/{id}/copy", args: []arg{argProgram, text("domain", "A domain that gets a new website"), {name: "site", kind: "site", about: "Or the domain of an existing website", to: "site"}, text("path", "A folder there"), yes("trial", "It is a test copy")}},
	{name: "put_test_live", about: "A test copy takes the place of the live one. The live one is backed up first.", method: act, path: "/apps/{id}/live", danger: true, args: []arg{argProgram, yes("db", "Its database too; otherwise what was written on the live website meanwhile stays")}},
	{name: "backup_app", about: "Makes a backup of one program with its database now.", method: act, path: "/apps/{id}/save", args: []arg{argProgram}},
	{name: "restore_app", about: "Puts a backup of a program back. What is there now is overwritten.", method: act, path: "/apps/{id}/back", danger: true, args: []arg{argProgram, need("name", "Its name from show_app")}},
	{name: "remove_app", about: "Deletes a program with its files, its database and its backups. The website stays.", method: act, path: "/apps/{id}/remove", danger: true, args: []arg{argProgram, argConfirm("Its address without https://, example.com/blog")}},
	{name: "find_wordpress", about: "Looks for WordPress that was installed by hand and puts it into list_apps, so that it can be cared for.", method: act, path: "/apps/find", args: []arg{{name: "site", kind: "site", about: "Only in this website", to: "site"}}},
	{name: "wordpress_parts", about: "Plugins and themes of a WordPress with their versions, what is on, and maintenance and debug mode. With words it also searches the catalog of WordPress.org.", method: look, path: "/apps/{id}/plugins", args: []arg{argProgram, arg{name: "words", kind: "text", about: "What to search for", to: "?q"}, arg{name: "kind", kind: "text", about: "plugin or theme", to: "?kind"}}},
	{name: "change_wordpress_part", about: "Installs, switches, updates or removes a plugin or theme of a WordPress. A backup is made before updates.", method: act, path: "/apps/{id}/parts", danger: true, args: []arg{argProgram, one("kind", "", "plugin", "theme").must(), one("do", "auto: WordPress updates it by itself, manual: it does not", "add", "on", "off", "update", "remove", "auto", "manual").must(), need("name", "Its short name, contact-form-7; all for update")}},
	{name: "check_wordpress", about: "Looks at the usual weak places of a WordPress: old versions, open sign-up, a user called admin, readable logs, changed files of WordPress itself.", method: look, path: "/apps/{id}/safety", args: []arg{argProgram}},
	{name: "fix_wordpress", about: "Puts right what check_wordpress found and marked with fix.", method: act, path: "/apps/{id}/fix", args: []arg{argProgram, need("which", "The name of the finding, or all")}},
	{name: "wordpress_mode", about: "Maintenance mode shows visitors a note instead of the website. Debug mode writes errors into a log only the owner can read.", method: act, path: "/apps/{id}/mode", args: []arg{argProgram, one("name", "", "maintenance", "debug").must(), yes("on", "On or off").must()}},
	{name: "wordpress_errors", about: "The errors a WordPress wrote down in debug mode.", method: look, path: "/apps/{id}/log", args: []arg{argProgram}},
	{name: "site_do", about: "restart starts the program or the PHP of a website again; purge empties its stored pages.", method: act, path: "/sites/{site}/do/{what}", args: []arg{argSite, one("what", "", "restart", "purge").must()}},
	{name: "remove_site", about: "Deletes a website for good.", method: act, path: "/sites/{site}/remove", danger: true, args: []arg{argSite, argConfirm("The domain"), yes("files", "Delete its files too"), yes("databases", "Delete its databases too")}},
	{name: "get_certificate", about: "Gets a free certificate for the domains of a website now.", method: act, path: "/sites/{site}/certificate", args: []arg{argSite}},
	{name: "site_logs", about: "The last 300 lines of a log: access (visits), app (what PHP or the program says, with its mistakes), error (what the web server could not do) or cron (scheduled jobs). A white page or a 500 is explained in app.", method: look, path: "/sites/{site}/logs", args: []arg{argSite, one("which", "access when left out", "access", "error", "app", "cron")}, shape: logLines},
	{name: "site_visitors", about: "Visits, traffic, pages and answers of a website lately.", method: look, path: "/sites/{site}/stats", args: []arg{argSite}},
	{name: "run_command", about: "Runs one line in the folder of a website as its owner, for instance \"composer install\", \"wp plugin list\" or \"npm run build\". It cannot leave the account.", method: act, path: "/sites/{site}/run", danger: true, args: []arg{argSite, need("command", "One line for the shell")}},
	{name: "deploy_site", about: "Brings the newest version of a website from its git address.", method: act, path: "/sites/{site}/deploy", danger: true, args: []arg{argSite}},

	{name: "show_watch", about: "Whether a website is up, how long its answers take, its share of the time in 24 hours, 7 and 30 days, and when it was away.", method: look, path: "/sites/{site}/watch", args: []arg{argSite}, shape: extra},
	{name: "set_watch", about: "How a website is watched. Two bad looks in a row make a message.", method: act, path: "/sites/{site}/watch", args: []arg{argSite, num("every", "Minutes between two looks: 1, 5 or 15; 0 stops watching"), text("path", "The page to ask for, / when never set"), text("word", "A word that has to stand on the page, empty for none"), num("slow", "Milliseconds from which an answer is slow")}},
	{name: "look_at_site", about: "Asks for the page of a website now and says whether it is there.", method: act, path: "/sites/{site}/watch/now", args: []arg{argSite}},
	{name: "check_site", about: "Finds out why a website does not work: program, files, owner, rights, PHP version, disk space, certificate. Each finding says what a repair would do.", method: look, path: "/sites/{site}/doctor", args: []arg{argSite}, shape: extra},
	{name: "repair_site", about: "Repairs what check_site found, without deleting files. Findings marked \"alone\" are only repaired when you name them.", method: act, path: "/sites/{site}/doctor", args: []arg{argSite, list("ids", "The findings to repair, all safe ones when left out")}},

	{name: "list_extensions", about: "Programs of others that stand in the menu of the panel and open with a ticket.", method: look, path: "/extensions"},
	{name: "add_extension", about: "Puts a program into the menu of the panel. It runs at its own https address. The answer holds the secret it checks tickets with; it is shown once.", role: panel.Admin, method: act, path: "/extensions", args: []arg{{name: "name", kind: "text", about: "What the menu calls it", need: true}, {name: "url", kind: "text", about: "Address people are led to, starts with https://", need: true}, text("about", "What it is for, in a few words"), one("who", "Who sees it", "customer", "reseller", "admin"), one("place", "Where it opens: a tab of the browser, a page of the panel, or a page of every website", "tab", "page", "site")}},
	{name: "change_extension", about: "Changes an extension or switches it off. Only the fields you send change.", role: panel.Admin, method: act, path: "/extensions/{id}", args: []arg{argExtension, text("name", "What the menu calls it"), text("url", "Address people are led to"), text("about", "What it is for"), one("who", "Who sees it", "customer", "reseller", "admin"), one("place", "Where it opens: a tab of the browser, a page of the panel, or a page of every website", "tab", "page", "site"), yes("off", "Nobody can open it")}},
	{name: "remove_extension", about: "Takes an extension out of the menu and forgets its secret.", role: panel.Admin, method: act, path: "/extensions/{id}/remove", danger: true, args: []arg{argExtension}},
	{name: "list_places", about: "Where messages about websites go besides e-mail (Telegram, Slack, Discord, an own address), what each place wants to hear, and which kinds there are.", method: look, path: "/notices"},
	{name: "add_place", about: "Adds a place for messages. For an own address the answer holds the secret that signs them; it is shown once.", method: act, path: "/notices", args: []arg{one("kind", "address gets JSON by POST", "telegram", "slack", "discord", "address").must(), text("name", "What to call it"), text("token", "Of the Telegram bot, from @BotFather"), text("chat", "Number of the Telegram chat"), text("url", "The webhook of Slack or Discord, or the own address, with https"), list("wants", "Kinds of messages, see list_places"), argOthers}},
	{name: "change_place", about: "Changes what a place hears. Only the fields you send change.", method: act, path: "/notices/{id}", args: []arg{argPlace, text("name", "What to call it"), list("wants", "Kinds of messages, all of them"), argOthers}},
	{name: "try_place", about: "Sends a message to a place to see whether it arrives.", method: act, path: "/notices/{id}/try", args: []arg{argPlace}},
	{name: "remove_place", about: "Sends no more messages to a place and forgets its address.", method: act, path: "/notices/{id}/remove", danger: true, args: []arg{argPlace}},

	{name: "show_address_rules", about: "What a website does with addresses and files: redirects, rewrites, headers. Also the names of the ready rules, and the same rules written as .htaccess, nginx or LiteSpeed.", method: look, path: "/sites/{site}/rules", args: []arg{argSite, one("as", "htaccess when left out", "htaccess", "nginx", "litespeed")}, shape: extra},
	{name: "add_address_rule", about: "Sends an address somewhere else, shows another file, or refuses it.", method: act, path: "/sites/{site}/rules/move", args: []arg{argSite,
		need("path", "The address, beginning with /"), one("how", "same: exactly this address, begins, ends, like: a regular expression", "same", "begins", "ends", "like").must(),
		{name: "code", kind: "number", about: "301 moved for good, 302 for now, 0 show \"to\" without changing the address, 403 forbidden, 404 not there, 410 gone", need: true}, text("to", "Where it leads: /new or https://…"), text("note", "What the rule is for")}},
	{name: "add_ready_rule", about: "Adds a set of address rules many websites want.", method: act, path: "/sites/{site}/rules/ready", args: []arg{argSite, need("name", "Its name from show_address_rules")}},
	{name: "address_rule_do", about: "Moves, switches or deletes an address rule by its place in the list. The first one is 0.", method: act, path: "/sites/{site}/rules/do/{what}", danger: true, args: []arg{argSite, one("what", "", "up", "down", "on", "off", "remove").must(), {name: "at", kind: "number", about: "Its place, from 0", need: true}}},
	{name: "read_server_rules", about: "Translates the rules of a .htaccess file or an nginx configuration for this website. With \"take\" they are put to work, otherwise it only shows what they mean.", method: act, path: "/sites/{site}/rules/read", args: []arg{argSite, need("text", "The file"), text("folder", "The folder it was in, / when left out"), yes("take", "Use them")}},

	{name: "show_gate", about: "Who gets into a website: the lock on countries and the rules for addresses.", method: look, path: "/sites/{site}/gate", args: []arg{argSite}, shape: extra},
	{name: "lock_countries", about: "Lets only visitors from some countries in, or keeps some out. An empty mode opens the website for everybody.", method: act, path: "/sites/{site}/gate", args: []arg{argSite, one("mode", "only: nobody else gets in, not: everybody but them, empty: no lock", "", "only", "not").must(), list("countries", "Two letters each: TR, DE").as("lands")}},
	{name: "add_gate_rule", about: "Allows or blocks visitors for a part of a website. Rules are read from the top.", method: act, path: "/sites/{site}/gate/rules", args: []arg{argSite, one("do", "", "allow", "block").must(), list("from", "Addresses, networks or countries. Leave it out for everybody"), text("path", "/wp-admin with everything below it"), text("method", "GET, POST …"), list("agents", "Parts of the name of a browser or robot"), text("note", "What the rule is for")}},

	{name: "list_files", about: "What is in a folder. The websites are in \"sites\".", method: look, path: "/files", args: []arg{text("path", "The folder, \"sites\" when left out"), argFiles}},
	{name: "find_files", about: "Looks for files by name or by the text in them, in a folder and everything below it.", method: look, path: "/files/find", args: []arg{text("path", "The folder, \"sites\" when left out"), text("name", "A part of the name; * stands for anything"), text("text", "Text the file has in it"), argFiles}},
	{name: "folder_size", about: "What a file or a folder with everything below it takes.", method: look, path: "/files/size", args: []arg{need("path", "The file or folder"), argFiles}},
	{name: "read_file", about: "The text of a file. Long files come in parts.", method: look, path: "/files/edit", args: []arg{need("path", "sites/example.com/public/index.php"), {name: "from", kind: "number", about: "The first line, 1 when left out", to: "-"}, {name: "lines", kind: "number", about: "How many lines, 1000 when left out", to: "-"}, argFiles}, shape: fileLines},
	{name: "write_file", about: "Writes a whole text file. What was in it is gone.", method: act, path: "/files/write", danger: true, args: []arg{need("path", "The file"), {name: "text", kind: "text", about: "All of its text"}, yes("check", "Look at the grammar of PHP and JSON first and save nothing with a mistake"), argFiles}},
	{name: "make_folder", about: "Makes a folder.", method: act, path: "/files/mkdir", args: []arg{need("path", "The folder"), argFiles}},
	{name: "copy_files", about: "Copies files and folders into another folder.", method: act, path: "/files/copy", danger: true, args: []arg{list("paths", "What to copy").must(), need("to", "The folder they go to"), argExists, argInto, argFiles}},
	{name: "move_files", about: "Moves files and folders into another folder.", method: act, path: "/files/move", danger: true, args: []arg{list("paths", "What to move").must(), need("to", "The folder they go to"), argExists, argInto, argFiles}},
	{name: "move_file", about: "Moves or renames one file or folder.", method: act, path: "/files/move", danger: true, args: []arg{need("path", "What to move"), need("to", "Its new place and name"), argExists, argFiles}},
	{name: "file_rights", about: "Changes who may read or write a file or folder.", method: act, path: "/files/chmod", args: []arg{need("path", "The file or folder"), need("mode", "644, 755 …"), yes("deep", "Everything below it as well; files do not become programs by this"), argFiles}},
	{name: "repair_owner", about: "Gives files that belong to somebody else back to the account, for instance after work as root.", method: act, path: "/files/own", args: []arg{list("paths", "The files and folders").must(), argFiles}},
	{name: "remove_files", about: "Puts files and folders into the bin. They leave it by themselves after 30 days.", method: act, path: "/files/remove", danger: true, args: []arg{list("paths", "What to delete").must(), yes("forever", "Delete them at once, without the bin"), argFiles}},
	{name: "list_bin", about: "What is in the bin of the file manager, each thing with its id.", method: look, path: "/files/bin", args: []arg{argFiles}, shape: part("files")},
	{name: "restore_files", about: "Puts things from the bin back where they were.", method: act, path: "/files/restore", args: []arg{list("ids", "Their ids from list_bin").must().as("paths"), argExists, argFiles}},
	{name: "empty_bin", about: "Deletes things in the bin for good.", method: act, path: "/files/empty", danger: true, args: []arg{list("ids", "Their ids from list_bin. Without them the whole bin is emptied").as("paths"), argFiles}},
	{name: "pack_files", about: "Packs files and folders into an archive.", method: act, path: "/files/pack", args: []arg{list("paths", "What to pack").must(), need("to", "The archive: name.zip, name.tar.gz or name.tar.zst"), argExists, argFiles}},
	{name: "look_into_archive", about: "What is in an archive, without unpacking it.", method: look, path: "/files/peek", args: []arg{need("path", "The archive"), argFiles}},
	{name: "unpack_file", about: "Unpacks an archive.", method: act, path: "/files/unpack", danger: true, args: []arg{need("path", "The archive"), text("to", "The folder it goes to"), argExists, argFiles}},
	{name: "fetch_file", about: "Loads a file from an https address on the internet into a folder.", method: act, path: "/files/fetch", args: []arg{need("url", "https://…"), need("to", "The folder it goes to"), text("name", "What it is called, the name it has there when left out"), argExists, argFiles}},

	{name: "show_scan", about: "What the last virus scan found: suspicious files, and files that are locked up.", method: look, path: "/scan", args: []arg{argFiles}, shape: part("scan")},
	{name: "run_scan", about: "Looks for viruses in all files of an account. It runs in the background: show_work tells how far it is.", method: act, path: "/scan", args: []arg{argFiles}},
	{name: "lock_files", about: "Locks suspicious files up, so that nothing can run them. They can come back.", method: act, path: "/scan/lock", args: []arg{list("paths", "From \"found\" in show_scan").must(), argFiles}},
	{name: "unlock_files", about: "Brings locked files back to their places. The website can run them again.", method: act, path: "/scan/back", danger: true, args: []arg{list("paths", "From \"locked\" in show_scan").must(), argFiles}},
	{name: "call_harmless", about: "Tells the scan that files it found are harmless. It does not mention them again.", method: act, path: "/scan/fine", danger: true, args: []arg{list("paths", "From \"found\" in show_scan").must(), argFiles}},
	{name: "remove_locked_files", about: "Deletes locked files for good.", method: act, path: "/scan/remove", danger: true, args: []arg{list("paths", "From \"locked\" in show_scan").must(), argFiles}},
	{name: "scan_every_night", about: "Scans the files of all accounts on a server every night, or stops that.", role: panel.Admin, method: act, path: "/scan/nights", args: []arg{num("server", "Its number, 1 when left out").as("?server"), yes("on", "true: every night").must()}},

	{name: "list_databases", about: "All databases with their size and login name.", method: look, path: "/databases", shape: part("databases")},
	{name: "show_database", about: "The tables of a database, or 50 rows of one table.", method: look, path: "/databases/{database}", args: []arg{argDatabase, text("table", "Show the rows of this table"), num("page", "Which 50 rows, from 0")}},
	{name: "make_database", about: "Makes a database and a user for it. The password is in the answer and is not shown again.", method: act, path: "/databases", args: []arg{need("name", "A short name"), one("engine", "mariadb when left out", "mariadb", "mysql", "postgresql", "mongodb"), {name: "site", kind: "site", about: "The website it belongs to"}, argFor}},
	{name: "query_database", about: "Runs SQL in a database, or a command like db.names.find({}) in MongoDB. It can change and delete everything in there.", method: act, path: "/databases/{database}/query", danger: true, args: []arg{argDatabase, need("sql", "The statement or the command")}},
	{name: "database_password", about: "Gives the user of a database a new password. Programs that still have the old one stop working.", method: act, path: "/databases/{database}/password", danger: true, args: []arg{argDatabase, text("name", "One of its other users. Left out: its first user"), text("password", "Leave it out and the panel makes one")}},
	{name: "add_database_user", about: "Makes one more user for a database, with a password of its own that is in the answer and not shown again. It may change everything in there or only read.", method: act, path: "/databases/{database}/users", args: []arg{argDatabase, need("name", "A short name"), one("access", "What it may do", "read", "all").must(), text("password", "Leave it out and the panel makes one")}},
	{name: "database_user_access", about: "Changes what one of the other users of a database may do. show_database lists them.", method: act, path: "/databases/{database}/users/access", danger: true, args: []arg{argDatabase, need("name", "The user"), one("access", "What it may do", "read", "all").must()}},
	{name: "remove_database_user", about: "Takes one of the other users of a database away. The data stays, programs that sign in with it stop working.", method: act, path: "/databases/{database}/users/remove", danger: true, args: []arg{argDatabase, need("name", "The user")}},
	{name: "remove_database", about: "Deletes a database for good.", method: act, path: "/databases/{database}/remove", danger: true, args: []arg{argDatabase, argConfirm("Its name")}},
	{name: "open_database", about: "Makes an address that opens a database in phpMyAdmin or Adminer. It works once, within a minute, and only in a browser where the same person is signed in to the panel. Give it to the person.", method: act, path: "/databases/{database}/open", args: []arg{argDatabase}},
	{name: "show_fast_memory", about: "The private Redis and Memcached of an account: whether they are on, how much memory they may take, and where the websites find them.", method: look, path: "/databases", args: []arg{{name: "account", kind: "person", about: "E-mail address of the account. Leave it out for yourself", to: "?user", staff: true}}, shape: part("caches")},
	{name: "set_fast_memory", about: "Switches a private Redis or Memcached on or off. The websites of the account start anew for a moment.", method: act, path: "/databases/cache", args: []arg{one("name", "Which one", "redis", "memcached").must(), num("memory", "How much it may take, in MB. 0 switches it off").must(), argFor}},

	{name: "list_jobs", about: "Commands that run at fixed times, and how the last run went.", method: look, path: "/cron", shape: part("jobs")},
	{name: "save_job", about: "Runs a command at fixed times. With an id it changes that job.", method: act, path: "/cron", args: []arg{{name: "site", kind: "site", about: "The website it runs in", need: true}, need("when", "Five fields as in cron: \"0 3 * * *\" is every night at three"), need("command", "One line"), num("id", "The job to change"), yes("off", "Keep it, but do not run it")}},
	{name: "run_job", about: "Runs a job now.", method: act, path: "/cron/{id}/run", args: []arg{num("id", "Its number from list_jobs").must()}},
	{name: "remove_job", about: "Deletes a job.", method: act, path: "/cron/{id}/remove", danger: true, args: []arg{num("id", "Its number from list_jobs").must()}},

	{name: "list_mail", about: "The domains with e-mail, their mailboxes and forwards.", method: look, path: "/mail", shape: part("domains")},
	{name: "show_mail", about: "One domain with e-mail: mailboxes, forwards, and the DNS records it needs.", method: look, path: "/mail/{domain}", args: []arg{argMail}},
	{name: "add_mail_domain", about: "Switches e-mail on for a domain.", method: act, path: "/mail", args: []arg{need("domain", "The domain"), argFor}},
	{name: "save_mailbox", about: "Makes a mailbox, or changes one with its id: password, size, automatic answer.", method: act, path: "/mail/{domain}/boxes", args: []arg{argMail, num("id", "The mailbox to change"), text("name", "The part before the @"), text("password", "Its password"), num("quota", "MB"), yes("off", "No letters go in or out"), text("subject", "Subject of the automatic answer"), text("reply", "The automatic answer; empty means none")}},
	{name: "remove_mailbox", about: "Deletes a mailbox with all its letters.", method: act, path: "/mail/{domain}/boxes/{box}/remove", danger: true, args: []arg{argMail, num("box", "Its number from show_mail").must()}},
	{name: "add_forward", about: "Sends letters for one address on to another.", method: act, path: "/mail/{domain}/aliases", args: []arg{argMail, need("name", "The part before the @"), need("to", "The address they go to")}},
	{name: "find_letters", about: "What happened to letters of a domain: arrived, waiting, sent back or refused, and why. The last three days, or one day.", method: look, path: "/mail/{domain}/trace", args: []arg{argMail, need("who", "Address or part of it, of the sender or the receiver").as("?who"), text("day", "A day like 2027-01-31").as("?day")}},
	{name: "set_mail_spam", about: "How strictly spam is kept out of a domain, and who always or never gets through. What is left out stays.", method: act, path: "/mail/{domain}/spam", args: []arg{argMail, one("strength", "How strictly", "gentle", "normal", "strict", "off"), list("allow", "All addresses or @domains that always get through"), list("block", "All addresses or @domains that never do")}},
	{name: "add_mail_filter", about: "Sorts the letters of a mailbox by themselves: into a folder, on to another address, or into the trash.", method: act, path: "/mail/{domain}/boxes/{box}/filters", args: []arg{argMail, num("box", "Its number from show_mail").must(), one("in", "Where to look", "from", "to", "subject").must(), need("has", "What stands there"), one("do", "What happens", "move", "forward", "trash").must(), text("to", "The folder or the address")}},
	{name: "add_mailboxes", about: "Makes many mailboxes at once, all or none. The answer holds the passwords that were made up.", method: act, path: "/mail/{domain}/import", args: []arg{argMail, need("list", "A line for each: address,password,MB. The last two may be missing")}},
	{name: "fetch_mailbox", about: "Brings the letters of a mailbox over from another provider. Nothing is deleted there and nothing comes twice. It runs in the background.", method: act, path: "/mail/{domain}/boxes/{box}/fetch", args: []arg{argMail, num("box", "Its number from show_mail").must(), need("host", "Mail server of the old provider, like imap.example.com"), num("port", "993 when left out"), need("user", "User name there"), need("password", "Password there"), yes("all", "The spam folder and the trash too")}},
	{name: "empty_mailbox", about: "Deletes letters of a mailbox. They do not come back.", method: act, path: "/mail/{domain}/boxes/{box}/empty", danger: true, args: []arg{argMail, num("box", "Its number from show_mail").must(), one("what", "spam: the spam folder and the trash; old: older than some days; all: every letter", "spam", "old", "all").must(), num("days", "For old")}},
	{name: "set_mail_place", about: "Says where the mailboxes of a domain are. The DNS records change with it: look at show_mail afterwards.", method: act, path: "/mail/{domain}/ways", danger: true, args: []arg{argMail, one("where", "elsewhere: at another provider; spare: letters wait here while the main server is away; on this server when left out", core.MailElse, core.MailSpare)}},
	{name: "set_mail_copy", about: "Sends a copy of every letter from and to a domain to one address.", method: act, path: "/mail/{domain}/copy", danger: true, args: []arg{argMail, text("copy", "The address; no copies when left out")}},
	{name: "send_mail_through", about: "Sends the letters of a domain through another mail server. The password is tried first.", method: act, path: "/mail/{domain}/out", danger: true, args: []arg{argMail, text("host", "Name of that server; the usual way when left out"), num("port", "587 or 465"), text("user", "User name there"), text("password", "Password there; the old one stays when left out")}},
	{name: "list_mailing_lists", about: "The mailing lists of a domain: one address, and what is written to it goes to everybody on the list.", method: look, path: "/mail/{domain}/lists", args: []arg{argMail}, shape: mailingLists},
	{name: "show_mailing_list", about: "Who is on a mailing list, and to whom letters do not arrive.", method: look, path: "/mail/{domain}/lists/{list}", args: []arg{argMail, argList}, shape: part("people")},
	{name: "make_mailing_list", about: "Makes a mailing list. People are added with mailing_list_people.", method: act, path: "/mail/{domain}/lists", args: []arg{argMail, need("name", "The part before the @"), need("title", "What the receivers see"), one("kind", "Who writes: news for a few people, talk for everybody on it", "news", "talk").must(), text("owners", "Addresses of those who look after it and may always write, with commas").must(), text("writers", "Others who may write, for news"), yes("join", "Whether people can join by letter; yes when left out"), yes("tag", "Puts the title in front of every subject")}},
	{name: "mailing_list_people", about: "Puts people on a mailing list or takes them off. Only add people who asked for it.", method: act, path: "/mail/{domain}/lists/{list}/people", args: []arg{argMail, argList, text("add", "Addresses, with commas"), text("remove", "Addresses, with commas")}},
	{name: "remove_mailing_list", about: "Deletes a mailing list with the addresses on it.", method: act, path: "/mail/{domain}/lists/{list}/remove", danger: true, args: []arg{argMail, argList}},
	{name: "mail_queue", about: "Letters that wait on a server because they could not be delivered yet, and why.", role: panel.Admin, method: look, path: "/servers/{server}/queue", args: []arg{argServer}},
	{name: "mail_senders", about: "Which mailboxes, domains and websites of a server send how much, and who is stopped for sending too much.", role: panel.Admin, method: look, path: "/servers/{server}/sending", args: []arg{argServer}},
	{name: "remove_forward", about: "Deletes a forward.", method: act, path: "/mail/{domain}/aliases/{forward}/remove", danger: true, args: []arg{argMail, num("forward", "Its number from show_mail").must()}},

	{name: "list_domains", about: "The domains whose DNS is kept here.", method: look, path: "/dns"},
	{name: "show_domain", about: "The DNS records of a domain.", method: look, path: "/dns/{domain}", args: []arg{argZone}},
	{name: "add_domain", about: "Keeps the DNS of a domain here.", method: act, path: "/dns", args: []arg{need("domain", "The domain"), argFor}},
	{name: "save_record", about: "Adds a DNS record, or changes one with its id.", method: act, path: "/dns/{domain}/records", danger: true, args: []arg{argZone, num("id", "The record to change"), need("name", "@ for the domain itself, or the part in front of it"), one("type", "", kindNames()...).must(), need("value", "What it says, written as in a zone file"), num("prio", "For MX and SRV"), num("ttl", "Seconds it may be remembered")}},
	{name: "remove_record", about: "Deletes a DNS record.", method: act, path: "/dns/{domain}/records/{record}/remove", danger: true, args: []arg{argZone, num("record", "Its number from show_domain").must()}},
	{name: "sign_domain", about: "DNSSEC for a domain on or off. After switching it on, show_domain has the line for the registrar. Take that line away there before switching it off.", method: act, path: "/dns/{domain}/dnssec", danger: true, args: []arg{argZone, yes("on", "Off when left out")}},
	{name: "export_domain", about: "The DNS records of a domain as a zone file (BIND).", method: look, path: "/dns/{domain}/file", args: []arg{argZone}},
	{name: "import_domain", about: "Takes DNS records over from a zone file or from the name servers that answer now. Without take it only lists what would come, go and be left out: show that to the person first.", method: act, path: "/dns/{domain}/import", danger: true, args: []arg{argZone, text("text", "The zone file (BIND)"), yes("ask", "Ask the name servers that answer now instead"), text("server", "Only this one, for \"ask\""), yes("usual", "The template for new domains instead"), yes("keep", "Leave the domain itself and www as they are"), yes("clear", "Delete everything else"), yes("take", "Really do it")}},
	{name: "show_dns_template", about: "The records new domains begin with, and the words that are filled in.", role: panel.Reseller, method: look, path: "/dns/template"},
	{name: "save_dns_template", about: "Adds a line to the records new domains begin with, or changes one with its id. Words such as {{ip}} are filled in.", role: panel.Reseller, method: act, path: "/dns/template", danger: true, args: []arg{num("id", "The line to change"), need("name", "@ for the domain itself, or the part in front of it"), one("type", "", kindNames()...).must(), need("value", "What it says"), num("prio", "For MX and SRV"), num("ttl", "Seconds it may be remembered")}},
	{name: "remove_dns_template", about: "Deletes a line of the records new domains begin with.", role: panel.Reseller, method: act, path: "/dns/template/lines/{line}/remove", danger: true, args: []arg{num("line", "Its number from show_dns_template").must()}},
	{name: "show_name_servers", about: "The second name servers and whether they answer with the same version.", role: panel.Admin, method: look, path: "/dns/second"},
	{name: "add_name_server", about: "Lets another server answer for all domains too: one of this panel, or a foreign one by zone transfer. A foreign one gets a key that is shown once.", role: panel.Admin, method: act, path: "/dns/second", args: []arg{num("server", "Number of a server of this panel, from show_name_servers"), text("address", "Or the IP address of a foreign one"), text("name", "Its name, such as ns2.example.com"), yes("no_key", "Without a key, for services that know none")}},
	{name: "remove_name_server", about: "Takes a second name server away.", role: panel.Admin, method: act, path: "/dns/second/{second}/remove", danger: true, args: []arg{num("second", "Its number from show_name_servers").must()}},

	{name: "test_address", about: "Gives a website a public address at Cloudflare for a while, to show it before it has a domain. Its answer or show_site holds the address.", method: act, path: "/sites/{site}/test", args: []arg{argSite, num("minutes", "How long, 60 when left out")}},
	{name: "end_test_address", about: "Closes the test address of a website.", method: act, path: "/sites/{site}/test/end", args: []arg{argSite}},
	{name: "show_cloudflare", about: "The linked Cloudflare account and its domains.", method: look, path: "/cloudflare"},
	{name: "show_cloudflare_domain", about: "A domain at Cloudflare: records and settings.", method: look, path: "/cloudflare/{domain}", args: []arg{argCloud}},
	{name: "save_cloudflare_record", about: "Adds a DNS record at Cloudflare, or changes one with its id.", method: act, path: "/cloudflare/{domain}/records", danger: true, args: []arg{argCloud, text("id", "The record to change"), need("name", "@ for the domain itself, or the part in front of it"), one("type", "", panel.CloudTypes...).must(), need("value", "What it says"), yes("proxied", "Visitors go through Cloudflare"), num("prio", "For MX and SRV")}},
	{name: "remove_cloudflare_record", about: "Deletes a DNS record at Cloudflare.", method: act, path: "/cloudflare/{domain}/records/{record}/remove", danger: true, args: []arg{argCloud, need("record", "Its id from show_cloudflare_domain")}},
	{name: "set_cloudflare", about: "Changes a setting of a domain at Cloudflare. ssl: off, flexible, full or strict (strict is right here); development: on asks the server for every page for three hours; attack: on checks every visitor.", method: act, path: "/cloudflare/{domain}/set/{what}", danger: true, args: []arg{argCloud, one("what", "", "ssl", "development", "attack").must(), need("value", "on, off or the mode")}},
	{name: "clear_cloudflare", about: "Makes Cloudflare forget its copies of a domain, all or single addresses.", method: act, path: "/cloudflare/{domain}/purge", args: []arg{argCloud, list("files", "Whole addresses; all when left out")}},

	{name: "list_work", about: "What runs in the background or ran lately.", method: look, path: "/tasks"},
	{name: "show_work", about: "How far one piece of work is, with its log.", method: look, path: "/tasks/{id}", args: []arg{num("id", "Its number").must()}},
	{name: "stop_work", about: "Stops work that can be stopped, such as copying or unpacking files. What was done until then stays.", method: act, path: "/tasks/{id}/stop", args: []arg{num("id", "Its number").must()}},
	{name: "activity", about: "Who changed what lately.", method: look, path: "/activity"},
	{name: "read_page", about: "Any other page of the panel as data, for what no other tool shows: /access (FTP and SSH), /account/usage, /sites/NUMBER/settings.", method: look, path: "/", args: []arg{need("path", "The address, beginning with /").as("/")}},

	{name: "list_team", about: "The people who work in this account with a sign-in of their own, and what each one may do. Only the owner can change it, on the page of the panel.", method: look, path: "/team", shape: part("people")},
	{name: "show_sign_in", about: "Where people sign in to the panel: the addresses of resellers and whether they work, the name, the colour and the logo there, and who needs a second step. Only a person can change it, on the page Sign-in.", role: panel.Reseller, method: look, path: "/signin"},
	{name: "list_accounts", about: "The accounts you look after: resellers and customers with their packages.", role: panel.Reseller, method: look, path: "/customers", shape: part("people")},
	{name: "show_account", about: "One account: its websites and how much of its limits is used.", role: panel.Reseller, method: look, path: "/customers/{account}", args: []arg{argPerson}},
	{name: "make_account", about: "Makes an account. Without \"invite\" the answer holds the password.", role: panel.Reseller, method: act, path: "/customers", args: []arg{need("email", "E-mail address"), text("name", "Name of the person"), text("short", "Its name on the server, small letters and numbers. Made from the address when left out").as("account"), text("password", "Its password. The panel makes one when left out"), one("role", "customer when left out", panel.Customer, panel.Reseller), {name: "package", kind: "package", about: "Name of the package, from list_packages", to: "plan", need: true}, yes("invite", "Send a letter with a link to choose the password"), one("locale", "Language of the panel", "tr", "en")}},
	{name: "change_account", about: "Changes the package, the address, the name or the password of an account. What is left out stays.", role: panel.Reseller, method: act, path: "/customers/{account}", args: []arg{argPerson, {name: "package", kind: "package", about: "Name of the package", to: "plan"}, text("email", "New e-mail address"), text("name", "Name of the person"), text("password", "New password"), text("note", "A note only you see")}},
	{name: "invite_account", about: "Sends a letter with a link for a new password.", role: panel.Reseller, method: act, path: "/customers/{account}/invite", args: []arg{argPerson}},
	{name: "sign_in_link", about: "A link that opens the panel for this person once, within two minutes, without the password. A second step is still asked for. For programs such as a shop where the customer has signed in already.", role: panel.Reseller, method: act, path: "/customers/{account}/link", args: []arg{argPerson}},
	{name: "pause_account", about: "Switches an account and its websites off, or on again.", role: panel.Reseller, method: act, path: "/customers/{account}/pause", danger: true, args: []arg{argPerson, yes("on", "true switches it off, false on again").must()}},
	{name: "show_traffic", about: "What visitors downloaded from your websites, by month and by website, and how much of the package is used.", method: look, path: "/account/usage"},
	{name: "open_traffic", about: "Opens the websites of an account whose traffic is used up, until the end of the month.", role: panel.Reseller, method: act, path: "/customers/{account}/traffic", args: []arg{argPerson}},
	{name: "remove_account", about: "Deletes an account with its websites, databases and letters for good.", role: panel.Reseller, method: act, path: "/customers/{account}/remove", danger: true, args: []arg{argPerson, argConfirm("Its short name, \"account\" in list_accounts")}},
	{name: "give_more", about: "Gives one account more than its package has. It stays when the package changes. What is left out stays; 0 takes it back. show_account tells what there is now.", role: panel.Reseller, method: act, path: "/customers/{account}/extra", args: append([]arg{argPerson}, extras()...)},
	{name: "list_packages", about: "The packages and their limits. -1 means no limit; disk, RAM and traffic are in MB. \"off\" are the parts of the panel it does not have.", role: panel.Reseller, method: look, path: "/plans", shape: part("plans")},
	{name: "add_package", about: "Makes a package. A limit that is left out has no limit.", role: panel.Reseller, method: act, path: "/plans", args: append([]arg{need("name", "What it is called"), one("role", "For whom", "customer", "reseller")}, limitArgs()...)},
	{name: "change_package", about: "Changes a package for everybody who has it. What is left out stays.", role: panel.Reseller, method: act, path: "/plans/{package}", danger: true, args: append([]arg{{name: "package", kind: "package", about: "Its name", need: true}, text("name", "A new name")}, limitArgs()...)},

	{name: "list_servers", about: "The servers of this panel.", role: panel.Admin, method: look, path: "/servers"},
	{name: "show_server", about: "How a server is: load, memory, disk and its services.", role: panel.Admin, method: look, path: "/servers/{server}", args: []arg{argServer}},
	{name: "service", about: "Starts, stops or restarts a service of a server.", role: panel.Admin, method: act, path: "/servers/{server}/services/{name}/{what}", danger: true, args: []arg{argServer, need("name", "Its name from show_server"), one("what", "", "start", "stop", "restart").must()}},
	{name: "set_http3", about: "Offers HTTP/3 for the websites of a server, or stops that. show_server says whether its web server can and whether the firewall lets it through, under state.web.http3.", role: panel.Admin, method: act, path: "/servers/{server}/http3", args: []arg{argServer, yes("on", "true or false").must()}},
	{name: "show_load", about: "How busy a server was over the last days: processor, memory, disk and traffic, the busiest moment, and in how many days the disk is full. Also from which level on the administrators are warned.", role: panel.Admin, method: look, path: "/servers/{server}/load", args: []arg{argServer, num("days", "1 to 400, 30 when left out")}},
	{name: "set_warnings", about: "Says from how many percent on the administrators are warned about a server, 0 for never. What is left out stays.", role: panel.Admin, method: act, path: "/servers/{server}/levels", args: []arg{argServer, num("disk", "Percent of the disk"), num("memory", "Percent of the memory, for a quarter of an hour"), num("cpu", "Percent of the processor, for a quarter of an hour")}},
	{name: "check_server", about: "Finds what is wrong with a server: services, settings of the web server, ports, disk, firewall, clock, updates, websites, certificates. Each finding says what a repair would do. IDs that begin with \"advice:\" are no faults but would make it safer. Also what was started again by itself.", role: panel.Admin, method: look, path: "/doctor", args: []arg{num("server", "Its number, 1 when left out")}},
	{name: "repair_server", about: "Repairs what check_server found, without deleting data of customers. Findings marked \"alone\" are only repaired when you name them.", role: panel.Admin, method: act, path: "/doctor", args: []arg{list("ids", "The findings to repair, all safe ones when left out"), num("server", "Its number, 1 when left out").as("?server")}},
	{name: "show_updates", about: "Programs of a server with a newer version.", role: panel.Admin, method: look, path: "/servers/{server}/updates", args: []arg{argServer}},
	{name: "install_updates", about: "Installs the updates of a server.", role: panel.Admin, method: act, path: "/servers/{server}/updates/install", args: []arg{argServer, yes("safety", "Only the ones that close holes")}},
	{name: "update_panel", about: "Puts the newest version of this panel on a server. It is away for a few seconds, the websites keep running.", role: panel.Admin, method: act, path: "/servers/{server}/updates/self", danger: true, args: []arg{argServer}},
	{name: "list_programs", about: "What is installed on a server and what can be.", role: panel.Admin, method: look, path: "/software", args: []arg{num("server", "Its number, 1 when left out")}},
	{name: "install_program", about: "Installs a program on a server: php-8.4, node-24, mail, dns, ftp …", role: panel.Admin, method: act, path: "/software/{name}", args: []arg{need("name", "Its name from list_programs"), num("server", "Its number, 1 when left out").as("?server")}},
	{name: "choose_database_tools", about: "Which tool opens from the page of a database, for each kind. It has to be installed: phpmyadmin and adminer are in list_programs.", role: panel.Admin, method: act, path: "/tools", args: []arg{one("mariadb", "For MariaDB", "phpmyadmin", "adminer"), one("mysql", "For MySQL", "phpmyadmin", "adminer"), one("postgresql", "For PostgreSQL", "adminer"), one("mongodb", "For MongoDB", "adminer")}},
	{name: "show_security", about: "The firewall, locked out addresses and the last attacks.", role: panel.Admin, method: look, path: "/security", args: []arg{num("server", "Its number, 1 when left out")}},
	{name: "show_vpn", about: "Whether the panel stands behind a VPN, who needs it, and which devices may come through. Only a person can change this.", role: panel.Admin, method: look, path: "/vpn", shape: vpnShort},
	{name: "ban_address", about: "Locks an address out of the server, or lets it in again.", role: panel.Admin, method: act, path: "/security/{what}", args: []arg{one("what", "", "ban", "unban").must(), need("ip", "The address"), num("server", "Its number, 1 when left out").as("?server")}},
}

var (
	argDatabase  = arg{name: "database", kind: "database", about: "Its name", need: true}
	argMail      = arg{name: "domain", kind: "mail", about: "The domain", need: true}
	argList      = arg{name: "list", kind: "text", about: "Its name, the part before the @", need: true}
	argZone      = arg{name: "domain", kind: "zone", about: "The domain", need: true}
	argCloud     = arg{name: "domain", kind: "text", about: "The domain", need: true}
	argPerson    = arg{name: "account", kind: "person", about: "E-mail address of the account", need: true}
	argProgram   = arg{name: "id", kind: "number", about: "Its number from list_apps", need: true}
	argPlace     = arg{name: "id", kind: "text", about: "Its number from list_places, or mail for the e-mail address", need: true}
	argExtension = arg{name: "id", kind: "number", about: "Number of the extension, from list_extensions", need: true}
	argOthers    = arg{name: "others", kind: "yes", about: "Also about the websites of customers", staff: true}
	argServer    = arg{name: "server", kind: "number", about: "Its number from list_servers", need: true}
)

// What some answers look like for an AI: shorter than the page, because it has to remember all of it.

func overview(r *req, raw []byte, _ map[string]any) (any, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	sites, err := json.Marshal(m["sites"])
	if err != nil {
		return nil, err
	}
	if m["sites"], err = shortSites(r, sites, nil); err != nil {
		return nil, err
	}
	you := map[string]any{"email": r.U.Email, "name": r.U.Name, "role": r.U.Role, "language": r.U.Locale, "may_change": !r.U.ReadOnly}
	if t := r.U.Mate; t != nil {
		you["email"], you["name"], you["in_the_account_of"], you["what_you_do_there"] = t.Email, t.Name, r.U.Email, t.Rights.Title().EN
	}
	m["you"] = you
	return m, nil
}

func shortSites(_ *req, raw []byte, _ map[string]any) (any, error) {
	var all []panel.Site
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, s := range all {
		m := map[string]any{"id": s.ID, "domain": s.Domain, "kind": s.Kind, "version": cmp.Or(s.PHP.Version, s.App.Version), "owner": s.Owner, "folder": "sites/" + s.Dir, "certificate": s.Cert}
		if s.Kind == core.KindContainer {
			m["image"] = s.Container.Image
		}
		if s.Suspended {
			m["paused"] = true
		}
		out = append(out, m)
	}
	return out, nil
}

// extra is what a page of a website shows apart from the website.
func extra(_ *req, raw []byte, _ map[string]any) (any, error) {
	var p struct {
		Site struct {
			Rules json.RawMessage `json:"rules,omitempty"`
			Gate  json.RawMessage `json:"gate,omitempty"`
		} `json:"site"`
		Extra json.RawMessage `json:"extra"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.Site.Rules == nil && p.Site.Gate == nil {
		return p.Extra, nil
	}
	return map[string]any{"rules": p.Site.Rules, "gate": p.Site.Gate, "more": p.Extra}, nil
}

func part(name string) func(*req, []byte, map[string]any) (any, error) {
	return func(_ *req, raw []byte, _ map[string]any) (any, error) {
		var m map[string]json.RawMessage
		err := json.Unmarshal(raw, &m)
		return m[name], err
	}
}

func mailingLists(_ *req, raw []byte, _ map[string]any) (any, error) {
	var p struct {
		Domain struct {
			Lists []core.MailList `json:"lists"`
		} `json:"domain"`
	}
	err := json.Unmarshal(raw, &p)
	return append([]core.MailList{}, p.Domain.Lists...), err
}

func logLines(_ *req, raw []byte, _ map[string]any) (any, error) {
	var p struct {
		Extra struct {
			Lines []string `json:"lines"`
		} `json:"extra"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if len(p.Extra.Lines) == 0 {
		return "The log is empty.", nil
	}
	return strings.Join(p.Extra.Lines, "\n"), nil
}

func fileLines(_ *req, raw []byte, args map[string]any) (any, error) {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	at := func(name string, other int) int {
		if n, err := strconv.Atoi(fmt.Sprint(args[name])); err == nil && n > 0 {
			return n
		}
		return other
	}
	all := strings.SplitAfter(p.Text, "\n")
	from := min(at("from", 1)-1, len(all))
	to := min(from+min(at("lines", 1000), 100_000), len(all))
	out := strings.Join(all[from:to], "")
	if to < len(all) && all[to] != "" {
		out += fmt.Sprintf("\n[the file has %d lines, these are %d to %d]", len(all), from+1, to)
	}
	return out, nil
}

// extras are the arguments of give_more: one for each limit of a package.
func extras() (out []arg) {
	for _, f := range panel.Fields {
		about := "More " + strings.ToLower(f.Title.EN)
		if f.Unit != "" {
			about += ", in " + f.Unit
		}
		out = append(out, num(f.Key, about))
	}
	for _, r := range panel.Switches {
		out = append(out, yes(r.Key, r.Title.EN))
	}
	return out
}

// limitArgs are the arguments for the limits of a package.
func limitArgs() (out []arg) {
	for _, f := range panel.Fields {
		about := f.Title.EN
		if f.Unit != "" {
			about += " in " + f.Unit
		}
		out = append(out, num(f.Key, about+"; -1: no limit").as("limits."+f.Key))
	}
	for _, r := range panel.Switches {
		out = append(out, yes(r.Key, r.Title.EN).as("limits."+r.Key))
	}
	var keys []string
	for _, p := range panel.Features {
		keys = append(keys, p.Key)
	}
	return append(out, list("off", "Parts of the panel it does not have, all of them: "+strings.Join(keys, ", ")).as("limits.off"))
}
