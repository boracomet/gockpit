package web_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	gockpit "github.com/boracomet/gockpit/integrations/golang"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/web"
)

// connect gives a shop of this person its app password, and a larger package to sell.
func connect(t *testing.T, email string) helper {
	t.Helper()
	p := enter(t, email)
	var d web.Done
	if code := p.json("POST", "/orders/shops", `{"kit":"php"}`, &d); code != 200 || len(d.Show) != 4 || !strings.HasPrefix(d.Show[3].Value, "sha256//") {
		t.Fatalf("%s cannot connect a shop: %d %+v", email, code, d)
	}
	return helper{person: p, password: d.Show[2].Value}
}

func bigger(t *testing.T, email string) string {
	t.Helper()
	p := enter(t, email)
	name := "Buyuk " + email[:3]
	if code := p.json("POST", "/plans", `{"name":"`+name+`","role":"customer","limits":{"domains":4,"disk":4096,"traffic":20000,"ram":512,"cpu":50,"procs":40,"iops":300,"io":5,"databases":2,"mailboxes":5,"ftp":2,"cron":2,"backups":3,"targets":1,"apps":true}}`, nil); code != 200 {
		t.Fatalf("no larger package: %d", code)
	}
	return name
}

func TestShop(t *testing.T) {
	shop, big := connect(t, "ege@ajans.example"), bigger(t, "ege@ajans.example")
	call := func(name, in string) (int, map[string]any) { return shop.call("POST", "/api/"+name, in, nil) }
	data := func(m map[string]any) map[string]any { d, _ := m["data"].(map[string]any); return d }

	// It opens orders and nothing else.
	for _, x := range []string{"list_accounts", "make_account", "sign_in_link", "list_sites", "list_packages", "overview"} {
		if code, _ := call(x, `{"account":"selin"}`); code != 403 && code != 404 {
			t.Errorf("a shop may use %s: %d", x, code)
		}
	}
	for _, x := range []string{"/", "/customers", "/account", "/ai", "/tasks"} {
		if code, _ := shop.call("GET", x, "", map[string]string{"Accept": "application/json"}); code != 403 {
			t.Errorf("a shop may open %s: %d", x, code)
		}
	}
	if code, d := shop.call("GET", "/api", "", nil); code != 200 || d["paths"].(map[string]any)["/api/make_site"] != nil || d["paths"].(map[string]any)["/api/make_order"] == nil {
		t.Errorf("the description of a shop: %d %v", code, d)
	}
	if code, _ := call("adopt_order", `{"order":"A-1","account":"selin"}`); code != 403 && code != 404 {
		t.Errorf("a shop takes an account it never sold: %d", code)
	}

	order := `{"order":"T-1","email":"Tuna@Shops.example","name":"Tuna","package":"dükkân","domain":"tuna.shops.example","locale":"tr"}`
	code, d := call("make_order", order)
	first := data(d)
	if code != 200 || first["login"] != "tuna@shops.example" || first["password"] == nil || first["short"] != "tuna" {
		t.Fatalf("make_order: %d %v", code, d)
	}
	if s := first["letter"].(map[string]any)["text"].(string); !strings.Contains(s, "Merhaba Tuna") || !strings.Contains(s, first["password"].(string)) {
		t.Errorf("the letter: %s", s)
	}
	here.Panel.Wait(10e9)
	if _, d := call("show_order", `{"order":"T-1"}`); d["state"] != "ready" || d["domain"] != "tuna.shops.example" || d["shop"] == "" {
		t.Errorf("after a while: %v", d)
	}
	if code, d := call("make_order", order); code != 200 || data(d)["account_id"] != first["account_id"] {
		t.Errorf("twice: %d %v", code, d)
	}
	// One more order of the same person.
	if code, d := call("make_order", `{"order":"T-2","email":"tuna@shops.example","package":"Dükkân"}`); code != 200 || data(d)["login"] != "tuna+tuna2@shops.example" {
		t.Errorf("a second order: %d %v", code, d)
	}
	// The password is gone as soon as the customer has another one, and after a day.
	if code, d := call("change_order", `{"order":"T-2","password":"Yeni-Fincan-92","package":"`+big+`"}`); code != 200 {
		t.Errorf("change: %d %v", code, d)
	}
	if _, d := call("show_order", `{"order":"T-2"}`); d["password"] != nil || d["package"] != big {
		t.Errorf("an old password is shown: %v", d)
	}
	here.Later.Add(25 * 3600e9)
	_, d = call("show_order", `{"order":"T-1"}`)
	here.Later.Add(-25 * 3600e9)
	if d["password"] != nil {
		t.Error("the password is shown after a day")
	}
	for in, field := range map[string]string{
		`{"order":"ABC","email":"a@shops.example","package":"Dükkân"}`:                       "order",
		`{"order":"../1","email":"a@shops.example","package":"Dükkân"}`:                      "order",
		`{"order":"T-3","email":"nobody","package":"Dükkân"}`:                                "email",
		`{"order":"T-3","email":"a@shops.example","package":"Yok"}`:                          "package",
		`{"order":"T-3","email":"a@shops.example","package":"Dükkân","app":"yok"}`:           "app",
		`{"order":"T-3","email":"a@shops.example","package":"Dükkân","domain":"http://x/y"}`: "domain",
	} {
		if code, d := call("make_order", in); code != 422 || d["error"].(map[string]any)["field"] != field {
			t.Errorf("%s: %d %v", in, code, d)
		}
	}
	if code, _ := call("show_order", `{"order":"T-3"}`); code != 404 {
		t.Errorf("a refused order left something: %d", code)
	}

	// One click: once, and to the page that was asked for.
	_, d = call("order_link", `{"order":"T-1","open":"files"}`)
	to, err := url.Parse(data(d)["link"].(string))
	if err != nil {
		t.Fatal(err)
	}
	// Nobody becomes another person without being asked.
	if code, body := enter(t, "selin@butik.example").get(to.RequestURI()); code != 200 || !strings.Contains(body, "Selin") || !strings.Contains(body, "Tuna") {
		t.Errorf("a link for somebody who is signed in as another: %d", code)
	}
	jar, _ := cookiejar.New(nil)
	guest := person{t, &http.Client{Jar: jar}}
	res, err := guest.Get(site.URL + to.RequestURI())
	if err != nil || res.Request.URL.Path != "/files" {
		t.Fatalf("the link leads to %v %v", res.Request.URL, err)
	}
	res.Body.Close()
	if _, body := guest.get("/account"); !strings.Contains(body, "tuna@shops.example") {
		t.Error("somebody else is signed in")
	}
	jar, _ = cookiejar.New(nil)
	if code, _ := (person{t, &http.Client{Jar: jar}}).get(to.RequestURI()); code == 200 {
		t.Error("a link works twice")
	}
	if code, _ := call("order_link", `{"order":"T-1","open":"//evil.example"}`); code != 422 {
		t.Errorf("a link leads out: %d", code)
	}

	// Other shops know nothing about it.
	other := connect(t, "bora@panel.example")
	for x, in := range map[string]string{"show_order": `{"order":"T-1"}`, "order_link": `{"order":"T-1"}`, "pause_order": `{"order":"T-1","on":true}`, "remove_order": `{"order":"T-1","confirm":"T-1"}`} {
		if code, _ := other.call("POST", "/api/"+x, in, nil); code != 404 {
			t.Errorf("another shop may use %s: %d", x, code)
		}
	}
	if code, _ := enter(t, "defne@kahve.example").get("/orders"); code != 403 && code != 404 {
		t.Errorf("a customer sees orders: %d", code)
	}

	// The owner sees the pages, and can hand an account over that was there before.
	ege := shop.person
	for _, x := range []string{"/orders", "/orders/T-1", "/orders/T-2"} {
		if code, body := ege.get(x); code != 200 || !strings.Contains(body, "T-") {
			t.Errorf("%s: %d", x, code)
		}
	}
	var selin int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM users WHERE account = 'selin'`).Scan(&selin); err != nil {
		t.Fatal(err)
	}
	adopt := func(p person, n string) int {
		return p.json("POST", "/orders/adopt", fmt.Sprintf(`{"order":%q,"account":%d}`, n, selin), nil)
	}
	if a, b, c := adopt(ege, "T-1"), adopt(ege, "S-1"), adopt(ege, "S-2"); a != 409 || b != 200 || c != 409 {
		t.Errorf("handing over: %d %d %d", a, b, c)
	}

	// Work that still waits for a deleted account never reaches the next one: its number is not given out again.
	if a, b := deleteTwice(t, ege), deleteTwice(t, ege); b <= a {
		t.Errorf("a new account got the number of a deleted one: %d after %d", b, a)
	}
	for _, n := range []string{"T-1", "T-2"} {
		if code, _ := call("remove_order", `{"order":"`+n+`","confirm":"no"}`); code != 422 {
			t.Errorf("deleted without the number: %d", code)
		}
		if code, d := call("remove_order", `{"order":"`+n+`","confirm":"`+n+`"}`); code != 200 {
			t.Errorf("remove: %d %v", code, d)
		}
		here.Panel.Wait(10e9)
		if _, d := call("show_order", `{"order":"`+n+`"}`); d["state"] != "gone" {
			t.Errorf("after deleting: %v", d)
		}
	}
	if _, err := here.Panel.DB.Exec(`DELETE FROM orders WHERE user = ?`, selin); err != nil {
		t.Fatal(err)
	}
}

// deleteTwice makes an account, deletes it twice at once and returns its number.
func deleteTwice(t *testing.T, p person) int64 {
	t.Helper()
	var plan int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM plans WHERE name = 'Dükkân'`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if code := p.json("POST", "/customers", fmt.Sprintf(`{"role":"customer","email":"iki@shops.example","name":"Iki","account":"ikikez","plan":%d}`, plan), nil); code != 200 {
		t.Fatalf("no account: %d", code)
	}
	var id int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM users WHERE account = 'ikikez'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var tasks [2]int64
	var g sync.WaitGroup
	for i := range tasks {
		g.Go(func() {
			var d web.Done
			req, _ := http.NewRequest("POST", fmt.Sprintf("%s/customers/%d/remove", site.URL, id), strings.NewReader(`{"confirm":"ikikez"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
			if res, err := p.Do(req); err == nil {
				_ = json.NewDecoder(res.Body).Decode(&d)
				res.Body.Close()
			}
			tasks[i] = d.Task
		})
	}
	g.Wait()
	here.Panel.Wait(10e9)
	if tasks[0] != tasks[1] && tasks[0] != 0 && tasks[1] != 0 {
		t.Errorf("one account is deleted by two tasks: %v", tasks)
	}
	return id
}

// Many shops pause all late accounts in one minute, and an old password on the same server must not stop them.
func TestShopInAHurry(t *testing.T) {
	shop, ctx := connect(t, "ege@ajans.example"), context.Background()
	held := false
	for range 15 {
		_, err := here.Panel.ByToken(ctx, "gp_old", "198.51.100.7")
		held = held || core.AsError(err).Status == 429
	}
	if !held {
		t.Error("wrong app passwords are never slowed down")
	}
	var g sync.WaitGroup
	for range 40 {
		g.Go(func() {
			if _, err := here.Panel.ByToken(ctx, shop.password, "198.51.100.7"); err != nil {
				t.Errorf("the right one is held up: %v", err)
			}
		})
	}
	g.Wait()
}

func TestKits(t *testing.T) {
	ege := enter(t, "ege@ajans.example")
	for kit, file := range map[string]string{"whmcs": "modules/servers/gockpit/lib/Gockpit.php", "hostbill": "includes/modules/Hosting/gockpit/class.gockpit.php", "blesta": "components/modules/gockpit/apis/Gockpit.php", "wisecp": "coremio/modules/Servers/Gockpit/Gockpit.php",
		"fossbilling": "library/Server/Manager/Gockpit/Client.php", "clientexec": "plugins/server/gockpit/PluginGockpit.php", "php": "Gockpit.php", "node": "gockpit.mjs", "python": "gockpit.py", "golang": "gockpit.go"} {
		code, body := ege.get("/orders/module/" + kit)
		z, err := zip.NewReader(bytes.NewReader([]byte(body)), int64(len(body)))
		if code != 200 || err != nil {
			t.Fatalf("%s: %d %v", kit, code, err)
		}
		found := map[string]bool{}
		for _, f := range z.File {
			found[f.Name] = true
		}
		if !found[file] || !found["README.md"] {
			t.Errorf("%s misses something: %v", kit, found)
		}
	}
	if code, _ := ege.get("/orders/module/test"); code != 404 {
		t.Errorf("tests are handed out: %d", code)
	}
	// Every module brings the same library along.
	want, err := os.ReadFile("../../integrations/php/Gockpit.php")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"whmcs/modules/servers/gockpit/lib/Gockpit.php", "hostbill/includes/modules/Hosting/gockpit/lib/Gockpit.php", "clientexec/plugins/server/gockpit/lib/Gockpit.php", "wisecp/coremio/modules/Servers/Gockpit/lib/Gockpit.php", "blesta/components/modules/gockpit/apis/Gockpit.php", "fossbilling/library/Server/Manager/Gockpit/Client.php"} {
		if got, err := os.ReadFile("../../integrations/" + f); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s is not integrations/php/Gockpit.php: %v", f, err)
		}
	}
}

// TestModules sends an order through each module and library, over a real connection with TLS.
func TestModules(t *testing.T) {
	front := httptest.NewTLSServer(here.Web.Handler())
	defer front.Close()
	at, _ := url.Parse(front.URL)
	sum := sha256.Sum256(front.Certificate().RawSubjectPublicKeyInfo)
	pin := "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
	boss := "bora@panel.example"
	shop, big := connect(t, boss), bigger(t, boss)
	var small string
	if err := here.Panel.DB.QueryRow(`SELECT name FROM plans WHERE role = 'customer' AND owner = (SELECT id FROM users WHERE email = 'bora@panel.example') AND name <> ? ORDER BY id LIMIT 1`, big).Scan(&small); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "HOST="+at.Hostname(), "PORT="+at.Port(), "APP="+shop.password, "PIN="+pin, "PACKAGE="+small, "LARGER="+big)
	run := func(name string, argv ...string) {
		t.Run(name, func(t *testing.T) {
			if _, err := exec.LookPath(argv[0]); err != nil {
				t.Skip(argv[0] + " is not here")
			}
			c := exec.Command(argv[0], argv[1:]...)
			c.Env = env
			if out, err := c.CombinedOutput(); err != nil || bytes.Contains(out, []byte("BAD")) {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
	const dir = "../../integrations/test/"
	for _, m := range []string{"php", "whmcs", "hostbill", "blesta", "wisecp", "fossbilling", "clientexec"} {
		run(m, "php", dir+"stand.php", m)
	}
	run("node", "node", dir+"life.mjs")
	run("python", "python3", dir+"life.py")
	t.Run("go", func(t *testing.T) {
		ctx := context.Background()
		port, _ := strconv.Atoi(at.Port())
		s := &gockpit.Shop{Host: at.Hostname(), Port: port, Password: shop.password, Pin: pin}
		o, err := s.Make(ctx, gockpit.Order{Number: "go-1", Email: "go@shops.example", Package: small, Domain: "go.shops.example"})
		if err != nil || o.Password == "" || o.Letter.Text == "" {
			t.Fatalf("%+v %v", o, err)
		}
		if o, err = s.Wait(ctx, "go-1"); err != nil || o.State != "ready" {
			t.Errorf("%+v %v", o, err)
		}
		if to, err := s.Link(ctx, "go-1", ""); err != nil || !strings.Contains(to, "/login/link?word=") {
			t.Errorf("%s %v", to, err)
		}
		if err := s.Change(ctx, "go-1", map[string]string{"package": big}); err != nil {
			t.Error(err)
		}
		if err := s.Pause(ctx, "go-1"); err != nil {
			t.Error(err)
		}
		if all, err := s.All(ctx); err != nil || len(all) == 0 {
			t.Errorf("%v %v", all, err)
		}
		_, err = s.Make(ctx, gockpit.Order{Number: "go-2", Email: "go@shops.example", Package: "Yok"})
		if e, ok := err.(*gockpit.Error); !ok || e.Field != "package" {
			t.Errorf("%v", err)
		}
		if err := s.Remove(ctx, "go-1"); err != nil {
			t.Error(err)
		}
		if _, err := (&gockpit.Shop{Host: at.Hostname(), Port: port, Password: shop.password}).Show(ctx, "go-1"); err == nil {
			t.Error("a strange certificate is believed")
		}
		body := []byte(`{"a":1}`)
		now := here.Panel.Now().Unix()
		if sign := panel.Sign("s", now, body); !gockpit.Genuine(sign, body, "s") || gockpit.Genuine(sign, []byte("{}"), "s") || gockpit.Genuine(sign, body, "x") {
			t.Error("the signature of a message")
		}
	})
	here.Panel.Wait(10e9)
}
