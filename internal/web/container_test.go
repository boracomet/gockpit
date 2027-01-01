package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// form sends a form as the page does it.
func (p person) form(path string, v url.Values) (int, string) {
	p.Helper()
	req, _ := http.NewRequest("POST", site.URL+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return p.read(p.Do(req))
}

func TestContainerPages(t *testing.T) {
	p := enter(t, "bora@panel.example")
	last := func(op string) (s struct {
		core.Site
		Password string
		Back     bool
	}) {
		t.Helper()
		all := here.Engine.Calls(op)
		if err := json.Unmarshal(all[len(all)-1].In, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	send := func(path string, v url.Values) (int, string) {
		t.Helper()
		code, body := p.form(path, v)
		var done struct{ Task int64 }
		if _ = json.Unmarshal([]byte(body), &done); done.Task != 0 {
			p.finish(done.Task)
		}
		return code, body
	}
	form := url.Values{"domain": {"kutu.example"}, "kind": {"container"}, "image": {"ghcr.io/owner/App"}, "mounts": {"data:/data\r\nconf:/etc/app:ro\r\n"}, "env": {"A=1\r\nB=x=y"}, "inside": {""}, "start": {""}, "_data": {"1"}, "registry_user": {"ayse"}, "registry_password": {""}}
	if code, body := send("/sites", form); code != 422 || !strings.Contains(body, `"image"`) {
		t.Fatalf("a name with capitals: %d %s", code, body)
	}
	form.Set("image", "ghcr.io/owner/app")
	if code, body := send("/sites", form); code != 422 || !strings.Contains(body, `"registry_password"`) {
		t.Fatalf("a user without a password: %d %s", code, body)
	}
	form.Set("mounts", "../ali:/data")
	form.Set("registry_password", "cok-gizli")
	if code, body := send("/sites", form); code != 422 || !strings.Contains(body, `"mounts"`) {
		t.Fatalf("a folder of somebody else: %d %s", code, body)
	}
	form.Set("mounts", "data:/data\r\nconf:/etc/app:ro\r\n")
	if code, body := send("/sites", form); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	made := last("site.apply")
	if x := made.Container; made.Kind != core.KindContainer || x.Image != "ghcr.io/owner/app:latest" || x.Mounts.String() != "data:/data\nconf:/etc/app:ro" || x.User != "ayse" || x.Password != "cok-gizli" || made.App.Env["B"] != "x=y" || made.App.Version != "" {
		t.Errorf("%+v %+v", made.App, made.Container)
	}
	at := "/sites/" + jsonID(made.ID)

	// The password is locked in the database, and no answer has it.
	var kept, spec string
	if err := here.Panel.DB.QueryRow(`SELECT value, (SELECT spec FROM sites WHERE id = ?1) FROM settings WHERE key = 'registry:' || ?1`, made.ID).Scan(&kept, &spec); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(kept+spec, "cok-gizli") {
		t.Error("the password lies open in the database")
	}
	for _, path := range []string{at, at + "/settings", "/sites", "/tasks", "/activity"} {
		if _, body := p.get(path); strings.Contains(body, "cok-gizli") {
			t.Errorf("%s shows the password", path)
		}
		var v any
		p.json("GET", path, "", &v)
		if b, _ := json.Marshal(v); strings.Contains(string(b), "cok-gizli") {
			t.Errorf("%s answers with the password", path)
		}
	}
	if _, body := p.get(at + "/settings"); !strings.Contains(body, "conf:/etc/app:ro") || !strings.Contains(body, `value="ghcr.io/owner/app:latest"`) {
		t.Error("the settings do not show the container")
	}

	// An empty password keeps the old one. It never goes to another registry or with another name.
	set := url.Values{"kind": {"container"}, "container.image": {"ghcr.io/owner/app:2"}, "container.mounts": {""}, "container.user": {"ayse"}, "container.password": {""}}
	if code, body := send(at, set); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if x := last("site.apply").Container; x.Image != "ghcr.io/owner/app:2" || x.Password != "cok-gizli" || len(x.Mounts) != 0 {
		t.Errorf("%+v", x)
	}
	n := len(here.Engine.Calls("site.apply"))
	for _, c := range [][2]string{{"evil.example/owner/app:2", "ayse"}, {"ghcr.io.evil.example/a/b", "ayse"}, {"ghcr.io/owner/app:2", "veli"}} {
		set.Set("container.image", c[0])
		set.Set("container.user", c[1])
		if code, body := send(at, set); code != 422 {
			t.Errorf("the password went along to %s: %d %s", c, code, body)
		}
	}
	if len(here.Engine.Calls("site.apply")) != n {
		t.Error("something was sent")
	}

	// A newer version, and back.
	if code, _ := send(at+"/image", url.Values{}); code != 200 || last("site.image").Back || last("site.image").Password != "cok-gizli" {
		t.Errorf("%d %+v", code, last("site.image"))
	}
	if code, _ := send(at+"/image", url.Values{"back": {"true"}}); code != 200 || !last("site.image").Back {
		t.Errorf("%d %+v", code, last("site.image"))
	}
	var v struct{ State panel.State }
	if p.json("GET", at, "", &v); v.State.Image == nil || v.State.Image.Before == "" {
		t.Errorf("%+v", v.State.Image)
	}

	// Without a user the password is forgotten.
	set = url.Values{"container.user": {""}}
	send(at, set)
	var left int
	if err := here.Panel.DB.QueryRow(`SELECT count(*) FROM settings WHERE key = 'registry:' || ?`, made.ID).Scan(&left); err != nil || left != 0 || last("site.apply").Container.Password != "" {
		t.Error("the password is still there", left, err)
	}
	if code := p.json("POST", at+"/remove", `{"confirm":"kutu.example","files":true}`, nil); code != 200 {
		t.Error(code)
	}

	// Another kind of site has no container.
	if code := p.json("POST", "/sites/1/image", `{}`, nil); code != 409 {
		t.Errorf("an image for PHP: %d", code)
	}
}

// A package without programs has no containers either.
func TestContainerNeedsPrograms(t *testing.T) {
	const who = "kaan@yazilim.example"
	var old string
	if err := here.Panel.DB.QueryRow(`SELECT limits FROM users WHERE email = ?`, who).Scan(&old); err != nil {
		t.Fatal(err)
	}
	set := func(limits string) {
		if _, err := here.Panel.DB.Exec(`UPDATE users SET limits = ? WHERE email = ?`, limits, who); err != nil {
			t.Fatal(err)
		}
	}
	var l core.Limits
	if err := json.Unmarshal([]byte(old), &l); err != nil {
		t.Fatal(err)
	}
	l.Apps = false
	b, _ := json.Marshal(l)
	set(string(b))
	defer set(old)
	if code := enter(t, who).json("POST", "/sites", `{"domain":"kaan-kutu.example","kind":"container","image":"nginx"}`, nil); code != 409 {
		t.Errorf("%d", code)
	}
}

// A deleted site with a container comes back with the password for its registry. When its image does not come, its files
// do, and it is switched off.
func TestContainerComesBack(t *testing.T) {
	p := enter(t, "bora@panel.example")
	var plan int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM plans WHERE role = 'customer' AND limits LIKE '%"apps":true%' ORDER BY id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	id := p.send("/customers", `{"role":"customer","email":"kap@liman.example","name":"Kap","account":"kap","password":"`+stand.Password+`","plan":`+jsonID(plan)+`}`).Data.ID
	p.send("/sites", `{"user":`+jsonID(id)+`,"domain":"kap.example","kind":"container","image":"ghcr.io/owner/app:1","registry_user":"ayse","registry_password":"cok-gizli"}`)
	site := func() (n int64, stopped bool) {
		t.Helper()
		var raw string
		if err := here.Panel.DB.QueryRow(`SELECT id, spec FROM sites WHERE domain = 'kap.example'`).Scan(&n, &raw); err != nil {
			t.Fatal(err)
		}
		var s core.Site
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatal(err)
		}
		return n, s.App.Stopped
	}
	p.send("/backups", `{"user":`+jsonID(id)+`}`)
	s := p.backups(id)
	for _, c := range here.Engine.Calls("vault.save") {
		if strings.Contains(string(c.In), "cok-gizli") {
			t.Error("the password lies open in the backup")
		}
	}
	remove := func() {
		t.Helper()
		n, _ := site()
		if code := p.json("POST", "/sites/"+jsonID(n)+"/remove", `{"confirm":"kap.example","files":true}`, nil); code != 200 {
			t.Fatal(code)
		}
	}
	remove()
	p.send(s.newest()+"/restore", `{"all":true}`)
	all := here.Engine.Calls("site.apply")
	if last := string(all[len(all)-1].In); !strings.Contains(last, `"password":"cok-gizli"`) {
		t.Errorf("the password did not come back: %s", last)
	}

	remove()
	old := here.Engine.Answers["site.apply"]
	defer here.Engine.On("site.apply", old)
	here.Engine.On("site.apply", func(in json.RawMessage) (any, error) {
		var s core.Site
		if err := json.Unmarshal(in, &s); err != nil {
			return nil, err
		}
		if s.Domain == "kap.example" && !s.App.Stopped {
			return nil, core.Bad("image", core.T("No image.", "İmaj yok."))
		}
		return old(in)
	})
	files := len(here.Engine.Calls("vault.files"))
	var d struct{ Task int64 }
	p.json("POST", s.newest()+"/restore", `{"all":true}`, &d)
	if x := p.wait(d.Task); x.State != "failed" || !strings.Contains(x.Log, "kap.example") {
		t.Errorf("%s: %s", x.State, x.Log)
	}
	if _, stopped := site(); !stopped || len(here.Engine.Calls("vault.files")) != files+1 {
		t.Error("the site has to be off, and its files back")
	}
}

func TestComposePages(t *testing.T) {
	p := enter(t, "bora@panel.example")
	last := func() (s core.Site) {
		t.Helper()
		all := here.Engine.Calls("site.apply")
		if err := json.Unmarshal(all[len(all)-1].In, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	send := func(path string, v url.Values) (int, string) {
		t.Helper()
		code, body := p.form(path, v)
		var done struct{ Task int64 }
		if _ = json.Unmarshal([]byte(body), &done); done.Task != 0 {
			p.finish(done.Task)
		}
		return code, body
	}
	file := "services:\n  web: {image: 'owner/app:1', ports: ['80:3000'], environment: {DB: '${SECRET}'}}\n  db: {image: 'mariadb:11', ports: [3306], volumes: ['db:/var/lib/mysql'], environment: {MARIADB_PASSWORD: '${SECRET}'}}\n"
	form := url.Values{"domain": {"filo.example"}, "kind": {"container"}, "image": {""}, "mounts": {""}, "env": {""}, "inside": {""}, "compose": {file}}
	if code, body := send("/sites", form); code != 422 || !strings.Contains(body, `"main"`) {
		t.Fatalf("two open ports: %d %s", code, body)
	}
	form.Set("main", "web")
	if code, body := send("/sites", form); code != 422 || !strings.Contains(body, `"vars"`) || !strings.Contains(body, "SECRET") {
		t.Fatalf("a value is missing: %d %s", code, body)
	}
	form.Set("vars", "SECRET=a b=c")
	if code, body := send("/sites", form); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	s := last()
	if x := s.Container; s.Kind != core.KindContainer || x.Image != "docker.io/owner/app:1" || x.Inside != 3000 || s.App.Env["DB"] != "a b=c" || len(x.Beside) != 1 || x.Beside[0].Env["MARIADB_PASSWORD"] != "a b=c" || x.Beside[0].Mounts.String() != "data/db:/var/lib/mysql" {
		t.Fatalf("%+v", s)
	}
	at := "/sites/" + jsonID(s.ID)
	if _, body := p.get(at); !strings.Contains(body, "mariadb:11") || !strings.Contains(body, "data/db:/var/lib/mysql") {
		t.Error("the page does not show what stands beside it")
	}
	// Other settings leave the containers alone, and a new list does not mix with the old one.
	if code, body := send(at, url.Values{"container.image": {"owner/app:2"}}); code != 200 || len(last().Container.Beside) != 1 {
		t.Errorf("%d %s %+v", code, body, last().Container)
	}
	var done struct{ Task int64 }
	if code := p.json("POST", at, `{"container":{"beside":[{"name":"cache","image":"redis:7"}]}}`, &done); code != 200 {
		t.Error(code)
	}
	p.finish(done.Task)
	if x := last().Container.Beside; len(x) != 1 || x[0].Name != "cache" || len(x[0].Env) != 0 || len(x[0].Mounts) != 0 {
		t.Errorf("the old one shines through: %+v", x)
	}
	code, body := send(at+"/compose", url.Values{"compose": {"services: {web: {image: 'owner/app:3', volumes: ['/etc:/x']}}"}})
	if code != 200 || !strings.Contains(body, "/etc") || len(last().Container.Beside) != 0 || last().Container.Image != "docker.io/owner/app:3" || len(last().Container.Mounts) != 0 {
		t.Errorf("%d %s %+v", code, body, last().Container)
	}
	if code, _ := send("/sites/1/compose", url.Values{"compose": {"services: {a: {image: x}}"}}); code != 409 {
		t.Errorf("a site without a container: %d", code)
	}
}
