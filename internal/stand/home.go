package stand

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/wire"
)

// homes are real folders with sample files, looked after by the real program. Only the walls around it are missing.
type homes struct {
	dir string
	mu  sync.Mutex
	all map[string]http.Handler
}

var reAccount = regexp.MustCompile(`^[a-z][a-z0-9]{1,30}$`)

func (h *homes) serve(w http.ResponseWriter, r *http.Request, in json.RawMessage) {
	var who struct{ Account string }
	if r.Method == http.MethodPost {
		_ = json.Unmarshal(in, &who)
		r.Body = io.NopCloser(bytes.NewReader(in))
	} else {
		who.Account = r.URL.Query().Get("account")
	}
	if !reAccount.MatchString(who.Account) {
		wire.Fail(w, core.ErrNotFound)
		return
	}
	h.mu.Lock()
	c := h.all[who.Account]
	if c == nil {
		dir := filepath.Join(h.dir, who.Account)
		err := furnish(dir, who.Account)
		var home *files.Home
		if err == nil {
			home, err = files.Open(dir)
		}
		if err != nil {
			h.mu.Unlock()
			wire.Fail(w, err)
			return
		}
		if h.all == nil {
			h.all = map[string]http.Handler{}
		}
		c = home.Handler()
		h.all[who.Account] = c
	}
	h.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/files.own") {
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "out": map[string]int{"files": 3}})
		return
	}
	c.ServeHTTP(w, r)
}

// add makes the folder of a new website.
func (h *homes) add(in json.RawMessage) {
	var s core.Site
	if json.Unmarshal(in, &s) == nil && reAccount.MatchString(s.Account) && filepath.IsLocal(s.Dir) && s.Dir != "." {
		_ = os.MkdirAll(filepath.Join(h.dir, s.Account, "sites", s.Dir, s.Public), 0o755)
	}
}

const htaccess = `RewriteEngine On
RewriteRule ^menu/(.*)$ /urunler/$1 [R=301,L]
RewriteCond %{HTTP_USER_AGENT} semrush [NC]
RewriteRule .* - [F]
php_value memory_limit 256M
RewriteMap kucuk int:tolower
RewriteRule ^index\.php$ - [L]
RewriteCond %{REQUEST_FILENAME} !-f
RewriteCond %{REQUEST_FILENAME} !-d
RewriteRule . /index.php [L]
`

// furnish fills a home with what a small website has.
func furnish(dir, account string) error {
	var errs []error
	put := func(name, text string, mode os.FileMode, days int) {
		at := filepath.Join(dir, name)
		errs = append(errs, os.MkdirAll(filepath.Dir(at), 0o755), os.WriteFile(at, []byte(text), mode))
		when := time.Now().Add(-time.Duration(days*24+7) * time.Hour)
		errs = append(errs, os.Chtimes(at, when, when))
	}
	if account != "defne" {
		put("sites/panel-blog.example/public/index.html", "<!doctype html>\n<title>Blog</title>\n<h1>Merhaba</h1>\n", 0o644, 3)
		put("sites/panel-blog.example/public/style.css", "h1 { color: teal }\n", 0o644, 3)
		return errors.Join(errs...)
	}
	web := "sites/kahve.example/public/"
	put(web+"index.php", "<?php\ndefine('WP_USE_THEMES', true);\nrequire __DIR__ . '/wp-blog-header.php';\n", 0o644, 40)
	put(web+".htaccess", htaccess, 0o644, 8)
	put(web+"wp-config.php", "<?php\n/** Veritabanı ayarları */\ndefine('DB_NAME', 'defne_wp');\ndefine('DB_USER', 'defne_wp');\ndefine('DB_CHARSET', 'utf8mb4');\n\n$table_prefix = 'wp_';\n\nif (!defined('ABSPATH')) {\n\tdefine('ABSPATH', __DIR__ . '/');\n}\nrequire_once ABSPATH . 'wp-settings.php';\n", 0o600, 40)
	put(web+"robots.txt", "User-agent: *\nDisallow: /wp-admin/\n", 0o644, 30)
	put(web+"iletişim.html", "<!doctype html>\n<html lang=\"tr\">\n<head><meta charset=\"utf-8\"><title>İletişim</title></head>\n<body>\n\t<h1>Bize yazın</h1>\n</body>\n</html>\n", 0o644, 2)
	put(web+"eski-notlar.txt", "ba\xfel\xfdk\r\nfiyat listesi \xe7ok yak\xfdnda\r\n", 0o644, 900)
	put(web+"wp-admin/index.php", "<?php\n", 0o644, 40)
	put(web+"wp-includes/version.php", "<?php\n$wp_version = '7.0';\n", 0o644, 40)
	put(web+"wp-content/themes/kahve/style.css", "/* Theme Name: Kahve */\n:root {\n\t--koyu: #3b2a20;\n}\nbody {\n\tcolor: var(--koyu);\n\tfont: 16px/1.6 Georgia, serif;\n}\n", 0o644, 5)
	put(web+"wp-content/themes/kahve/functions.php", "<?php\nadd_action('wp_enqueue_scripts', function () {\n\twp_enqueue_style('kahve', get_stylesheet_uri(), [], '1.4');\n});\n", 0o644, 5)
	put(web+"wp-content/themes/kahve/app.js", "const menu = document.querySelector('#menu')\nmenu?.addEventListener('click', () => menu.classList.toggle('open'))\n", 0o644, 5)
	put(web+"wp-content/plugins/index.php", "<?php\n// Silence is golden.\n", 0o644, 40)
	put(web+"wp-content/uploads/2026/12/x.php", "<?php\n// a sample of what a virus scan finds, without the virus\n", 0o644, 0)
	put(web+"a\nb.txt", "a name with a line break\n", 0o644, 1)
	for i, n := range []string{"espresso", "latte", "bahçe", "tezgâh", "kruvasan", "vitrin"} {
		put(fmt.Sprintf("%swp-content/uploads/2026/%s.png", web, n), picture(i), 0o644, i)
	}
	put(web+"logo.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="28" fill="#8a5a3c"/><path d="M20 26h20v10a10 10 0 0 1-20 0zM40 28h4a4 4 0 0 1 0 8h-4" fill="#f6e7d8"/></svg>`, 0o644, 60)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range []string{"tema/style.css", "tema/index.php", "tema/images/bg.svg", "OKU.txt"} {
		w, err := z.Create(n)
		if err == nil {
			_, err = io.WriteString(w, strings.Repeat(n+"\n", 200))
		}
		errs = append(errs, err)
	}
	errs = append(errs, z.Close())
	put(web+"yedek.zip", b.String(), 0o644, 0)
	put("sites/api.kahve.example/server.js", "import http from 'node:http'\nhttp.createServer((_, r) => r.end('ok')).listen(process.env.PORT)\n", 0o644, 12)
	put("sites/api.kahve.example/package.json", "{\n  \"name\": \"api\",\n  \"type\": \"module\"\n}\n", 0o644, 12)
	put("sites/rapor.example/app.py", "def app(env, start):\n    start('200 OK', [('Content-Type', 'text/plain')])\n    return [b'ok']\n", 0o644, 12)
	errs = append(errs, os.Symlink("wp-content/uploads", filepath.Join(dir, web, "resimler")), os.Symlink("/etc", filepath.Join(dir, web, "disari")))
	return errors.Join(errs...)
}

// picture draws something with a few colours.
func picture(n int) string {
	m := image.NewRGBA(image.Rect(0, 0, 480, 320))
	for y := range 320 {
		for x := range 480 {
			a := math.Sin(float64(x)/(40+float64(n)*9)+float64(n)) + math.Cos(float64(y)/(30+float64(n)*7))
			m.Set(x, y, color.RGBA{uint8(150 + 40*a), uint8(100 + 25*a + float64(n)*12), uint8(70 + float64(n)*18), 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.String()
}
