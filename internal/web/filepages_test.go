package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/boracomet/gockpit/internal/files"
)

const pub = "sites/kahve.example/public"

// call sends a request with headers of its own and gives back the whole answer.
func (p person) call(method, path string, body io.Reader, head ...string) (*http.Response, string) {
	p.Helper()
	req, _ := http.NewRequest(method, site.URL+path, body)
	for i := 0; i+1 < len(head); i += 2 {
		req.Header.Set(head[i], head[i+1])
	}
	res, err := p.Do(req)
	if err != nil {
		p.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func (p person) number(email string) string {
	var all struct {
		People []struct {
			ID    int64
			Email string
		}
	}
	enter(p.T, "bora@panel.example").json("GET", "/customers", "", &all)
	for _, x := range all.People {
		if x.Email == email {
			return jsonID(x.ID)
		}
	}
	p.Fatalf("there is no %s", email)
	return ""
}

// The second window does not see more than the first: whoever asks for the files of somebody else gets nothing.
func TestFileBorders(t *testing.T) {
	kaan, ege := enter(t, "kaan@yazilim.example"), enter(t, "ege@ajans.example")
	defne := kaan.number("defne@kahve.example")
	at := "user=" + defne + "&path=" + url.QueryEscape(pub)
	before := len(here.Engine.Calls("files."))
	for who, p := range map[string]person{"Kaan": kaan, "Ege": ege} {
		for _, path := range []string{"/files?" + at, "/files/tree?" + at, "/files/size?" + at, "/files/info?" + at + "/wp-config.php", "/files/find?" + at + "&name=wp", "/files/bin?user=" + defne, "/files/peek?" + at + "/yedek.zip", "/files/edit?" + at + "/wp-config.php", "/files/get?" + at + "/wp-config.php", "/files/all?" + at, "/files/view?" + at + "/wp-content/uploads/2026/latte.png", "/files/part?user=" + defne + "&id=abcdefgh12"} {
			for _, accept := range []string{"text/html", "application/json"} {
				if res, body := p.call("GET", path, nil, "Accept", accept); res.StatusCode < 400 || strings.Contains(body, "DB_NAME") {
					t.Errorf("%s sees %s: %d", who, path, res.StatusCode)
				}
			}
		}
		for op, in := range map[string]string{"write": `{"path":"sites/x","text":"x"}`, "mkdir": `{"path":"sites/x"}`, "copy": `{"paths":["` + pub + `/wp-config.php"],"to":"sites"}`, "move": `{"path":"` + pub + `/index.php","to":"` + pub + `/x"}`, "remove": `{"paths":["` + pub + `"]}`, "restore": `{"paths":["x"]}`, "empty": `{}`, "pack": `{"paths":["` + pub + `"],"to":"sites/x.zip"}`,
			"unpack": `{"path":"` + pub + `/yedek.zip"}`, "chmod": `{"path":"` + pub + `","mode":"777"}`, "own": `{"path":"` + pub + `"}`, "fetch": `{"url":"https://example.com/x","to":"sites"}`, "clash": `{"paths":["x"],"to":"sites"}`, "finish": `{"name":"abcdefgh12","path":"sites/x"}`, "drop": `{"name":"abcdefgh12"}`} {
			if code := p.json("POST", "/files/"+op+"?user="+defne, in, nil); code < 400 {
				t.Errorf("%s does %s to the files of Defne: %d", who, op, code)
			}
		}
		for _, path := range []string{"/files/put?user=" + defne + "&path=sites/x", "/files/part?user=" + defne + "&id=abcdefgh12&at=0&size=1"} {
			if res, _ := p.call("PUT", path, strings.NewReader("x"), "Accept", "application/json"); res.StatusCode < 400 {
				t.Errorf("%s writes to %s: %d", who, path, res.StatusCode)
			}
		}
	}
	// Between two accounts: neither taking nor bringing.
	mine := kaan.number("kaan@yazilim.example")
	for _, in := range []struct{ user, body string }{
		{mine, `{"paths":["sites"],"to":"` + pub + `","into":` + defne + `}`}, {"0", `{"paths":["sites"],"to":"` + pub + `","into":` + defne + `,"exists":"replace"}`}, {defne, `{"paths":["` + pub + `/wp-config.php"],"to":"sites","into":` + mine + `}`},
	} {
		for _, op := range []string{"copy", "move"} {
			if code := kaan.json("POST", "/files/"+op+"?user="+in.user, in.body, nil); code < 400 {
				t.Errorf("%s from %s: %d", op, in.user, code)
			}
		}
	}
	for _, c := range here.Engine.Calls("files.")[before:] {
		if strings.Contains(string(c.In), `"defne"`) {
			t.Errorf("the engine was asked for %s in the home of Defne: %s", c.Op, c.In)
		}
	}
	// The places name nobody else.
	if _, body := kaan.call("GET", "/files/places", nil, "Accept", "application/json"); strings.Contains(body, "kahve") || strings.Contains(body, "panel-blog") {
		t.Errorf("Kaan learns of others: %s", body)
	}
}

// A file of a customer is only ever a picture, a film or a sound, or something to save. It never becomes a page.
func TestPreviews(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	put := func(name, text string) {
		t.Helper()
		if res, body := p.call("PUT", "/files/put?exists=replace&path="+url.QueryEscape(pub+"/"+name), strings.NewReader(text), "Accept", "application/json"); res.StatusCode != 200 {
			t.Fatalf("%s: %d %s", name, res.StatusCode, body)
		}
	}
	const evil = `<script>alert(1)</script>`
	put("kotu.html", evil)
	put("kotu.png", evil)
	put("kotu.svg", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)
	put("KOTU.PNG.html", evil)
	view := func(name string, head ...string) (*http.Response, string) {
		return p.call("GET", "/files/view?path="+url.QueryEscape(pub+"/"+name), nil, head...)
	}
	for _, name := range []string{"kotu.html", "KOTU.PNG.html", "index.php", "wp-config.php", ".htaccess", "kotu.svg", "disari/passwd", "resimler"} {
		if res, body := view(name); res.StatusCode < 400 {
			t.Errorf("%s is shown as %s: %.60s", name, res.Header.Get("Content-Type"), body)
		}
	}
	for name, kind := range map[string]string{"kotu.png": "image/png", "wp-content/uploads/2026/latte.png": "image/png", "kotu.svg": "image/svg+xml"} {
		res, _ := view(name, "Sec-Fetch-Dest", "image")
		h := res.Header
		if res.StatusCode != 200 || h.Get("Content-Type") != kind || h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox;") || strings.Contains(h.Get("Content-Security-Policy"), "allow-") || !strings.Contains(h.Get("Cache-Control"), "private") && !strings.Contains(h.Get("Cache-Control"), "no-store") {
			t.Errorf("%s: %d %v", name, res.StatusCode, h)
		}
	}
	res, whole := view("wp-content/uploads/2026/latte.png")
	size := strconv.Itoa(len(whole))
	res, some := view("wp-content/uploads/2026/latte.png", "Range", "bytes=10-19")
	if res.StatusCode != 206 || some != whole[10:20] || res.Header.Get("Content-Range") != "bytes 10-19/"+size {
		t.Errorf("a piece: %d %q %s", res.StatusCode, some, res.Header.Get("Content-Range"))
	}
	if res, some = view("wp-content/uploads/2026/latte.png", "Range", "bytes=99999999-"); res.StatusCode != 416 || some != "" {
		t.Errorf("a piece behind the end: %d", res.StatusCode)
	}
	for _, r := range []string{"bytes=5-1", "bytes=-5", "bytes=a-b", "bytes=0-1,3-4", "lines=1"} {
		if res, some = view("wp-content/uploads/2026/latte.png", "Range", r); res.StatusCode != 200 || len(some) != len(whole) {
			t.Errorf("%s: %d with %d bytes", r, res.StatusCode, len(some))
		}
	}
	for _, path := range []string{"/files/get?path=" + pub + "/kotu.html", "/files/get?path=" + url.QueryEscape(pub+"/"+files.Show("a\nb.txt")), "/files/all?path=" + pub + "/wp-content"} {
		res, _ := p.call("GET", path, nil)
		h := res.Header
		if res.StatusCode != 200 || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || h.Get("Content-Type") != "application/octet-stream" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %v", path, res.StatusCode, h)
		}
	}
	if res, _ := p.call("GET", "/files/get?path="+pub+"/disari/passwd", nil); res.StatusCode < 400 {
		t.Error("a link leads out of the home")
	}
	p.json("POST", "/files/remove", `{"forever":true,"paths":["`+pub+`/kotu.html","`+pub+`/kotu.png","`+pub+`/kotu.svg","`+pub+`/KOTU.PNG.html"]}`, nil)
}

// Names are text wherever they are shown.
func TestFileNames(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	names := []string{`<img src=x onerror=alert(1)>.txt`, `"onmouseover="alert(1).txt`, "satır\nsonu.txt", "\x1b[31mkırmızı.txt", "bozuk\xff\xfe.txt", "ters\u202Etxt.exe", `</script><script>alert(1)</script>.txt`, `{{.U.Email}}.txt`}
	paths := []string{}
	for _, n := range names {
		if runtime.GOOS == "darwin" && !utf8.ValidString(n) {
			continue // this system has no such names
		}
		shown := pub + "/" + files.Show(strings.ReplaceAll(n, "/", "∕"))
		paths = append(paths, shown)
		if res, body := p.call("PUT", "/files/put?path="+url.QueryEscape(shown), strings.NewReader("aranan"), "Accept", "application/json"); res.StatusCode != 200 {
			t.Fatalf("%q: %d %s", n, res.StatusCode, body)
		}
	}
	pages := []string{"/files?path=" + pub, "/files/find?path=" + pub + "&text=aranan"}
	for _, s := range paths {
		pages = append(pages, "/files/edit?path="+url.QueryEscape(s), "/files/info?path="+url.QueryEscape(s))
	}
	in, _ := json.Marshal(map[string]any{"paths": paths, "to": pub + "/adlar.zip"})
	if code := p.json("POST", "/files/pack", string(in), nil); code != 200 {
		t.Fatalf("pack: %d", code)
	}
	pages = append(pages, "/files/peek?path="+pub+"/adlar.zip")
	in, _ = json.Marshal(map[string]any{"paths": paths})
	check := func(path string) {
		t.Helper()
		code, body := p.get(path)
		if code != 200 {
			t.Errorf("%s: %d", path, code)
		}
		for _, bad := range []string{"<img src=x", "<script>alert", `"onmouseover="alert`, "\x1b", "satır\nsonu", "bozuk\xff", "defne@kahve.example.txt"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s has %q in it", path, bad)
			}
		}
		// The real name is in the addresses, but nobody reads it the wrong way round.
		if text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(body, ""); strings.Contains(text, "\u202E") {
			t.Errorf("%s turns the text round", path)
		}
	}
	for _, path := range pages {
		check(path)
	}
	if code := p.json("POST", "/files/remove", string(in), nil); code != 200 {
		t.Fatalf("remove: %d", code)
	}
	for _, path := range []string{"/files/bin", "/activity", "/"} {
		check(path)
	}
	p.json("POST", "/files/empty", `{}`, nil)
	p.json("POST", "/files/remove", `{"forever":true,"paths":["`+pub+`/adlar.zip"]}`, nil)
}

func TestUploads(t *testing.T) {
	p := enter(t, "defne@kahve.example")
	const id = "abcdefgh1234"
	part := func(at, size, text string) (int, string) {
		res, body := p.call("PUT", "/files/part?id="+id+"&at="+at+"&size="+size, strings.NewReader(text), "Accept", "application/json")
		return res.StatusCode, body
	}
	if code, body := part("0", "10", "01234"); code != 200 || !strings.Contains(body, `"have":5`) {
		t.Errorf("the first part: %d %s", code, body)
	}
	if code, body := part("7", "10", "xxx"); code != 409 || !strings.Contains(body, "offset") {
		t.Errorf("a part in the wrong place: %d %s", code, body)
	}
	if code := p.json("POST", "/files/finish", `{"name":"`+id+`","size":10,"path":"`+pub+`/teile.txt"}`, nil); code < 400 {
		t.Error("a half becomes a file")
	}
	var have files.Have
	if p.json("GET", "/files/part?id="+id, "", &have); have.Have != 5 {
		t.Errorf("%d bytes have arrived", have.Have)
	}
	if code, _ := part("5", "10", "56789"); code != 200 {
		t.Errorf("the second part: %d", code)
	}
	if code := p.json("POST", "/files/finish", `{"name":"`+id+`","size":10,"path":"`+pub+`/teile.txt"}`, nil); code != 200 {
		t.Errorf("finish: %d", code)
	}
	if _, body := p.call("GET", "/files/get?path="+pub+"/teile.txt", nil); body != "0123456789" {
		t.Errorf("the file is %q", body)
	}
	for _, bad := range []string{"../../x", "a/b", "short", "ABCDEFGHIJ", ""} {
		if res, _ := p.call("PUT", "/files/part?at=0&size=1&id="+url.QueryEscape(bad), strings.NewReader("x"), "Accept", "application/json"); res.StatusCode < 400 {
			t.Errorf("the part %q is taken", bad)
		}
	}

	// A form without a script, with names that want to go elsewhere. What is there stays.
	send := func(name, text string) int {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		w, _ := m.CreateFormFile("file", name)
		_, _ = io.WriteString(w, text)
		_ = m.Close()
		res, _ := p.call("POST", "/files/upload?path="+pub, &b, "Content-Type", m.FormDataContentType(), "Accept", "application/json")
		return res.StatusCode
	}
	for _, name := range []string{"../../../teile.txt", "teile.txt", "/etc/teile.txt"} {
		if code := send(name, name); code != 200 {
			t.Errorf("%s: %d", name, code)
		}
	}
	var f files.Folder
	p.json("GET", "/files?path="+pub, "", &f)
	n := 0
	for _, x := range f.Files {
		if strings.HasPrefix(x.Name, "teile") {
			n++
		}
	}
	if _, body := p.call("GET", "/files/get?path="+pub+"/teile.txt", nil); n != 4 || body != "0123456789" {
		t.Errorf("%d files, the first is %q", n, body)
	}
	if res, _ := p.call("PUT", "/files/put?path="+pub+"/x.txt", strings.NewReader("x"), "Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site"); res.StatusCode != 403 {
		t.Errorf("another website uploads: %d", res.StatusCode)
	}
	p.json("POST", "/files/remove", `{"forever":true,"paths":["`+pub+`/teile.txt","`+pub+`/teile (2).txt","`+pub+`/teile (3).txt","`+pub+`/teile (4).txt"]}`, nil)
}

// Long work has a number and can be stopped, but only by those who may see it.
func TestStopWork(t *testing.T) {
	p, kaan := enter(t, "defne@kahve.example"), enter(t, "kaan@yazilim.example")
	big := io.LimitReader(&counting{}, 600<<20)
	if res, body := p.call("PUT", "/files/put?path="+pub+"/gross.txt", big, "Accept", "application/json"); res.StatusCode != 200 {
		t.Skipf("no room for this test: %s", body)
	}
	t.Cleanup(func() {
		p.json("POST", "/files/remove", `{"forever":true,"paths":["`+pub+`/gross.txt","`+pub+`/gross.tar.gz"]}`, nil)
	})
	var d struct{ Task int64 }
	if code := p.json("POST", "/files/pack", `{"paths":["`+pub+`/gross.txt"],"to":"`+pub+`/gross.tar.gz"}`, &d); code != 200 || d.Task == 0 {
		t.Skipf("this machine is too fast: %d", code)
	}
	at := "/tasks/" + jsonID(d.Task)
	if code := kaan.json("POST", at+"/stop", `{}`, nil); code < 400 {
		t.Errorf("Kaan stops the work of Defne: %d", code)
	}
	if code := kaan.json("GET", at, "", nil); code < 400 {
		t.Errorf("Kaan sees the work of Defne: %d", code)
	}
	if code := p.json("POST", at+"/stop", `{}`, nil); code != 200 {
		t.Errorf("stop: %d", code)
	}
	var w struct{ State string }
	for end := time.Now().Add(15 * time.Second); w.State != "failed" && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		p.json("GET", at, "", &w)
	}
	if w.State != "failed" {
		t.Errorf("the work is %s", w.State)
	}
	left := ""
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		var f files.Folder
		left = ""
		p.json("GET", "/files?path="+pub, "", &f)
		for _, x := range f.Files {
			if strings.HasPrefix(x.Name, ".new-") || x.Name == "gross.tar.gz" {
				left = x.Name
			}
		}
		if left == "" {
			return
		}
	}
	t.Errorf("%s is left behind", left)
}

// counting is a text that takes a while to pack.
type counting struct {
	n    int
	left []byte
}

func (c *counting) Read(b []byte) (n int, err error) {
	for n < len(b) {
		if len(c.left) == 0 {
			c.n += 7919
			c.left = strconv.AppendInt(c.left[:0], int64(c.n)*2654435761%1e12, 10)
			c.left = append(c.left, '\n')
		}
		k := copy(b[n:], c.left)
		c.left, n = c.left[k:], n+k
	}
	return n, nil
}
