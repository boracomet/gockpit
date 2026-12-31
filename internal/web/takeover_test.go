package web_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

const oldShop = `server {
	listen 80;
	server_name eskidukkan.example www.eskidukkan.example;
	root /var/www/dukkan/public;
	location = /eski { return 301 /yeni; }
	location / { try_files $uri $uri/ /index.php?$query_string; }
	location ~ \.php$ { fastcgi_pass unix:/run/php/php8.3-fpm.sock; }
	sub_filter Eski Yeni;
}
server {
	listen 80;
	server_name kahve.example;
	root /var/www/kahve;
}
server {
	listen 80;
	server_name ic.eskidukkan.example;
	location / { proxy_pass http://127.0.0.1:3000; }
}`

func packed(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for n, text := range files {
		if err := w.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(text))
	}
	_ = w.Close()
	_ = z.Close()
	return b.Bytes()
}

func (p person) put(path string, raw []byte) (int, string) {
	p.Helper()
	req, _ := http.NewRequest("PUT", site.URL+path, bytes.NewReader(raw))
	req.Header.Set("Accept", "application/json")
	return p.read(p.Do(req))
}

// A customer brings an archive of an old server: a look that changes nothing, then only the ticked sites are made, only in
// their own account.
func TestTakeover(t *testing.T) {
	defne := enter(t, "defne@kahve.example")
	if _, body := defne.get("/takeover"); !strings.Contains(body, "/takeover/put") || strings.Contains(body, `name="here"`) || strings.Contains(body, `name="path"`) {
		t.Error("a customer is offered the files of the server, or nothing at all")
	}
	for _, bad := range []string{"/takeover?here=1", "/takeover?path=/etc/nginx"} {
		if code, _ := defne.get(bad); code != 403 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	for _, bad := range []string{`{"here":true,"sites":["cicek.example"]}`, `{"path":"/etc","sites":["cicek.example"]}`} {
		if code := defne.json("POST", "/takeover", bad, nil); code != 403 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _ := defne.put("/takeover/put", []byte("hello")); code != 422 {
		t.Errorf("a file without a site is kept: %d", code)
	}
	if code, _ := defne.put("/takeover/put", bytes.Repeat([]byte("a"), core.MaxArchive+1)); code != 422 {
		t.Errorf("a file that is too large: %d", code)
	}
	// Small as an archive and large as a file: the answer says so, and not that there is no website in it.
	if code, body := defne.put("/takeover/put", packed(t, map[string]string{"etc/nginx/nginx.conf": oldShop + strings.Repeat("# x\n", 1<<19)})); code != 422 || !strings.Contains(string(body), "too much") && !strings.Contains(string(body), "çok fazla") {
		t.Errorf("an archive with a file that is too large: %d %s", code, body)
	}
	if code, body := defne.put("/takeover/put", packed(t, map[string]string{"etc/nginx/nginx.conf": "http { include sites-enabled/*; }", "etc/nginx/sites-enabled/dukkan": oldShop, "../../etc/cron.d/x": "server { server_name kotu.example; }"})); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var v struct{ Old core.Old }
	if code := defne.json("GET", "/takeover", "", &v); code != 200 || len(v.Old.Sites) != 3 {
		t.Fatalf("%d %+v", code, v)
	}
	for _, s := range v.Old.Sites {
		if taken := s.Site.Domain == "kahve.example"; taken != (s.Why != core.Text{}) {
			t.Errorf("%s: %v", s.Site.Domain, s.Why)
		}
	}
	code, body := defne.get("/takeover")
	if code != 200 || !strings.Contains(body, `value="eskidukkan.example"`) || !strings.Contains(body, "sub_filter") || strings.Contains(body, "&lt;nil") {
		t.Errorf("the page: %d", code)
	}
	if ege := enter(t, "ege@ajans.example"); ege.json("GET", "/takeover", "", &v) != 200 {
		t.Error("the page of another person")
	} else if _, body := ege.get("/takeover"); strings.Contains(body, "eskidukkan") {
		t.Error("somebody else sees the archive")
	}
	if n := len(here.Engine.Calls("old.look")); n > 0 {
		t.Errorf("the server was asked %d times", n)
	}
	before := len(here.Engine.Calls("site.apply"))
	if code := defne.json("POST", "/takeover", `{"sites":["kahve.example"]}`, nil); code != 409 {
		t.Errorf("a site that is there already: %d", code)
	}
	if code := defne.json("POST", "/takeover", `{"sites":["eskidukkan.example"],"user":1}`, nil); code == 200 {
		t.Error("a customer makes sites for somebody else")
	}
	if code := defne.json("POST", "/takeover", `{"sites":["baska.example"]}`, nil); code != 422 {
		t.Errorf("a site that is not in it: %d", code)
	}
	if len(here.Engine.Calls("site.apply")) != before {
		t.Error("something was made already")
	}
	var done struct{ Task int64 }
	if code := defne.json("POST", "/takeover", `{"sites":["eskidukkan.example"],"files":true}`, &done); code != 200 || done.Task == 0 {
		t.Fatalf("%d %+v", code, done)
	}
	defne.finish(done.Task)
	if n := len(here.Engine.Calls("old.copy")); n > 0 {
		t.Errorf("files of the server were copied for a customer: %d", n)
	}
	var sites []core.Site
	defne.json("GET", "/sites", "", &sites)
	found := false
	for _, s := range sites {
		switch s.Domain {
		case "eskidukkan.example":
			found = true
			if s.PHP.Version != "8.3" || s.Public != "public" || len(s.Aliases) != 1 || len(s.Rules.Moves) != 2 || s.ForceHTTPS || s.Account != "defne" {
				t.Errorf("made %+v", s)
			}
		case "ic.eskidukkan.example", "kotu.example":
			t.Errorf("%s was not ticked", s.Domain)
		}
	}
	if !found {
		t.Error("the site is not there")
	}
	if code, _ := defne.post("/takeover/forget", url.Values{}); code != 200 {
		t.Error("the archive stays")
	}
	if v.Old = (core.Old{}); defne.json("GET", "/takeover", "", &v) != 200 || len(v.Old.Sites) > 0 {
		t.Error("the archive is still there")
	}
}

func (p person) finish(task int64) {
	p.Helper()
	for range 100 {
		var t struct {
			State, Log string
			Error      *core.Text
		}
		p.json("GET", "/tasks/"+jsonID(task), "", &t)
		if t.State == "done" {
			return
		}
		if t.State == "failed" {
			p.Fatalf("%v\n%s", t.Error, t.Log)
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.Fatal("it takes too long")
}

// The administrator reads the server itself: with files, passwords stay hidden, and a pasted text works too.
func TestTakeoverHere(t *testing.T) {
	bora := enter(t, "bora@panel.example")
	code, body := bora.get("/takeover?here=1")
	if code != 200 || !strings.Contains(body, `name="files"`) || !strings.Contains(body, "/var/www/cicek") || !strings.Contains(body, `<input type="hidden" name="here" value="on">`) {
		t.Fatalf("%d %.2000s", code, body)
	}
	code, body = bora.post("/takeover/read", url.Values{"text": {oldShop}})
	if code != 200 || !strings.Contains(body, `<textarea name="text" hidden>server {`) {
		t.Fatalf("%d %.2000s", code, body)
	}
	if code, _ = bora.post("/takeover/read", url.Values{"text": {" "}}); code != 422 {
		t.Errorf("nothing pasted: %d", code)
	}
	var d struct {
		Data core.Old
		Task int64
	}
	secret := "server { listen 80; server_name kilit.example; root /var/www/k; auth_basic x; auth_basic_user_file /etc/nginx/pw; }"
	if code, _ := bora.put("/takeover/put", packed(t, map[string]string{"nginx/nginx.conf": "http { " + secret + " }", "nginx/pw": "ali:$apr1$abcdefgh$0123456789012345678901\n"})); code != 200 {
		t.Fatal(code)
	}
	if _, body := bora.get("/takeover"); strings.Contains(body, "$apr1$") || !strings.Contains(body, "kilit.example") {
		t.Error("the password is on the page, or the site is not")
	}
	var v struct{ Old core.Old }
	bora.json("GET", "/takeover", "", &v)
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), "$apr1$") || len(v.Old.Sites) != 1 || len(v.Old.Sites[0].Site.Lock) != 1 {
		t.Errorf("%s", raw)
	}
	if code := bora.json("POST", "/takeover", `{"sites":["kilit.example"]}`, &d); code != 200 {
		t.Fatal(code)
	}
	bora.finish(d.Task)
	hash := false
	for _, c := range here.Engine.Calls("site.apply") {
		hash = hash || strings.Contains(string(c.In), "$apr1$abcdefgh$")
	}
	if !hash {
		t.Error("the old password does not come along")
	}
	if code := bora.json("POST", "/takeover", `{"here":true,"files":true,"sites":["cicek.example","api.cicek.example"]}`, &d); code != 200 {
		t.Fatal(code)
	}
	bora.finish(d.Task)
	copied := here.Engine.Calls("old.copy")
	if len(copied) != 1 || !strings.Contains(string(copied[0].In), `"copy":"/var/www/cicek"`) {
		t.Errorf("copied %v", copied)
	}
}

// The team of the administrator reads no files of the server this way, whatever else they may do. The team of a customer
// takes over sites for the account they work in.
func TestTakeoverByATeam(t *testing.T) {
	for role, in := range map[string]panel.SaveMate{"everything": {Role: panel.RoleAll}, "websites": {Role: panel.RoleSites}} {
		in.Email = strings.ToLower(in.Role) + "@yonetim.example"
		_, p := mate(t, "bora@panel.example", in)
		before := len(here.Engine.Calls("old.look")) + len(here.Engine.Calls("old.copy"))
		for _, path := range []string{"/takeover?here=1", "/takeover?path=/etc"} {
			if code := p.json("GET", path, "", nil); code < 400 {
				t.Errorf("%s: %s answers %d", role, path, code)
			}
		}
		for _, body := range []string{`{"here":true}`, `{"path":"/root"}`} {
			if code := p.json("POST", "/takeover/read", body, nil); code < 400 {
				t.Errorf("%s: reads with %s: %d", role, body, code)
			}
			if code := p.json("POST", "/takeover", body[:len(body)-1]+`,"files":true,"sites":["cicek.example"]}`, nil); code < 400 {
				t.Errorf("%s: takes over with %s: %d", role, body, code)
			}
		}
		if n := len(here.Engine.Calls("old.look")) + len(here.Engine.Calls("old.copy")); n != before {
			t.Errorf("%s: the engine read files of the server", role)
		}
		if code, body := p.get("/takeover"); code != 200 || strings.Contains(body, `name="here"`) || strings.Contains(body, `name="path"`) {
			t.Errorf("%s: the page offers the files of the server: %d", role, code)
		}
		var v struct {
			Data core.Old `json:"data"`
		}
		text, _ := json.Marshal(map[string]string{"text": oldShop})
		if code := p.json("POST", "/takeover/read", string(text), &v); code != 200 || len(v.Data.Sites) == 0 || v.Data.Sites[0].Site.Nginx != "" {
			t.Errorf("%s: %d, own lines of nginx: %q", role, code, v.Data.Sites[0].Site.Nginx)
		}
	}
	boss, defne := somebody(t, "bora@panel.example"), somebody(t, "defne@kahve.example")
	if err := here.Panel.SetExtra(t.Context(), boss, defne.ID, core.Limits{Domains: 5}); err != nil { // other tests filled the package
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = here.Panel.SetExtra(context.Background(), boss, defne.ID, core.Limits{}) })
	_, p := mate(t, defne.Email, panel.SaveMate{Role: panel.RoleSites, Email: "aktaran@kahve.example"})
	text, _ := json.Marshal(map[string]any{"text": "server { listen 80; server_name ekipten.example; root /var/www/x; }", "sites": []string{"ekipten.example"}})
	if code := p.json("POST", "/takeover", string(text), nil); code != 200 {
		t.Fatalf("a member with the websites: %d", code)
	}
	here.Panel.Wait(10 * time.Second)
	all, err := here.Panel.Sites(t.Context(), defne, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range all {
		if s.Domain == "ekipten.example" {
			if err := here.Panel.RemoveSite(t.Context(), defne, s.ID, s.Domain, true, false); err != nil {
				t.Error(err)
			}
			here.Panel.Wait(10 * time.Second)
			return
		}
	}
	tasks, _ := here.Panel.Tasks(t.Context(), defne, 3)
	t.Errorf("the site was not made in the account of the owner: %+v", tasks)
}
