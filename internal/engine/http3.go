package engine

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// HTTP/3 is HTTPS over UDP (QUIC). Browsers learn of it from a header of the first answer and come back that way; where
// UDP does not get through they stay with what they have. Nginx knows it when its package was built with it, LiteSpeed
// always, Apache not at all.
//
// One listener for each address belongs to the default server and is the only one with reuseport; the sites join it. A
// site without HTTP/3 does not, so whoever asks for it that way meets the empty default server and no rule is left out.

// HTTP3 is what a server can do about it.
type HTTP3 struct {
	Can  bool      `json:"can"`
	On   bool      `json:"on"`
	Shut bool      `json:"shut,omitempty"` // the firewall keeps UDP 443 closed
	Why  core.Text `json:"why,omitzero"`   // why it cannot
}

type http3State struct {
	Off bool `json:"off"`
}

// quicNginx tells whether the nginx on this server was built with HTTP/3.
var quicNginx = sync.OnceValue(func() bool {
	b, _ := exec.Command("nginx", "-V").CombinedOutput()
	return strings.Contains(string(b), "--with-http_v3_module")
})

// http3Can says why the web server in front has no HTTP/3, or nothing when it has.
func http3Can(front string) core.Text {
	switch {
	case front == "apache":
		return core.T("Apache has no HTTP/3. With Nginx or LiteSpeed in front it works.", "Apache'de HTTP/3 yok. Önde Nginx ya da LiteSpeed olursa çalışır.")
	case front == "nginx" && !quicNginx():
		return core.T("The Nginx of this system was built without HTTP/3. A newer version of the system has it, for example Debian 13.", "Bu sistemdeki Nginx, HTTP/3 olmadan derlenmiş. Sistemin daha yeni bir sürümünde var, örneğin Debian 13.")
	}
	if name := quicTaken(); name != "" {
		return core.Tf("Another program on this server uses the port of HTTP/3 (UDP 443): %s.", "Sunucudaki başka bir program HTTP/3'ün portunu (UDP 443) kullanıyor: %s.", name)
	}
	return core.Text{}
}

func http3On() bool {
	if st, _ := load[http3State]("web", "http3"); st.Off {
		return false
	}
	return http3Can(front()) == core.Text{}
}

// http3For tells whether a site speaks it. Cloudflare never asks a server that way, so a site that lets in nobody else
// does not have to listen.
func http3For(s *core.Site) bool { return !s.NoHTTP3 && !s.OnlyCloud && http3On() }

func http3Now() HTTP3 {
	h := HTTP3{Why: http3Can(front())}
	h.Can, h.On = h.Why == core.Text{}, http3On()
	if f, err := savedWall(); err == nil {
		h.Shut = h.On && f.On && !quicOpen(f.Open)
	}
	return h
}

func quicOpen(open []core.Port) bool {
	return slices.ContainsFunc(open, func(p core.Port) bool { return p.Proto == "udp" && p.Number <= 443 && max(p.Number, p.To) >= 443 })
}

// A web server that cannot have the port keeps all its old settings, and says so only in its log. So the port is looked
// at first. The answer holds for a few seconds, because it is asked for every site.
var quicPort struct {
	mu   sync.Mutex
	at   time.Time
	name string
}

func quicTaken() string {
	quicPort.mu.Lock()
	defer quicPort.mu.Unlock()
	if time.Since(quicPort.at) < 10*time.Second {
		return quicPort.name
	}
	quicPort.at, quicPort.name = time.Now(), ""
	used := false
	for _, f := range []string{"/proc/net/udp", "/proc/net/udp6"} {
		b, _ := os.ReadFile(f)
		used = used || udpUsed(string(b), 443)
	}
	if used {
		out, _ := output(context.Background(), "ss", "-Hulpn", "sport = :443")
		quicPort.name = stranger(out)
	}
	return quicPort.name
}

// udpUsed looks for a local port in /proc/net/udp.
func udpUsed(table string, port int) bool {
	end := ":" + strings.ToUpper(hex4(port))
	for l := range strings.Lines(table) {
		if f := strings.Fields(l); len(f) > 3 && strings.HasSuffix(f[1], end) && strings.HasSuffix(f[2], ":0000") {
			return true
		}
	}
	return false
}

func hex4(n int) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[n>>12&15], digits[n>>8&15], digits[n>>4&15], digits[n&15]})
}

var reHolder = regexp.MustCompile(`\(\("([^"]{1,40})"`)

// stranger finds a program in the answer of ss that is none of the web servers.
func stranger(ss string) string {
	for l := range strings.Lines(ss) {
		if strings.TrimSpace(l) == "" {
			continue
		}
		m := reHolder.FindStringSubmatch(l)
		if m == nil {
			return "?"
		}
		if !slices.Contains([]string{"nginx", "litespeed", "lshttpd", "openlitespeed"}, m[1]) {
			return m[1]
		}
	}
	return ""
}

// nginxMain writes the part of nginx that belongs to no site.
func nginxMain(st *steps) error {
	text, err := render(nginxBase, map[string]any{"V6": v6(), "Certs": certDir(0), "Etc": brand.Etc, "Acme": acmeDir, "Quic": http3On()})
	if err != nil {
		return err
	}
	return st.put("/etc/nginx/conf.d/"+brand.Bin+".conf", text, 0o644)
}

// setHTTP3 turns it on or off for the whole server.
func (e *Engine) setHTTP3(ctx context.Context, on bool) error {
	f := front()
	if why := http3Can(f); on && why != (core.Text{}) {
		return core.Conflict(why)
	}
	if on {
		if err := e.openQuic(ctx); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	was, _ := load[http3State]("web", "http3")
	if err := save("web", "http3", http3State{!on}); err != nil {
		return err
	}
	st := &steps{changed: map[string]bool{}}
	err := e.allFronts(ctx, st)
	if err != nil {
		st.back()
		_ = save("web", "http3", was)
		_ = e.reloadWeb(context.WithoutCancel(ctx))
		return core.Conflict(core.T("The web server refused these settings, so nothing was changed.", "Web sunucusu bu ayarları kabul etmedi, bu yüzden hiçbir şey değiştirilmedi.")).With(err)
	}
	if !on && (f == "openlitespeed" || f == "litespeed") { // when it only reads its settings anew it hands the open port on
		return systemctl(ctx, "restart", webUnit(f))
	}
	return nil
}

// allFronts writes what the program in front knows about every site and lets it read that once.
func (e *Engine) allFronts(ctx context.Context, st *steps) error {
	sites, err := loadAll[core.Site]("sites")
	if err != nil {
		return err
	}
	if front() == "nginx" {
		if err := nginxMain(st); err != nil {
			return err
		}
	}
	for _, s := range sites {
		if err := frontFiles(st, seen(s)); err != nil {
			return err
		}
	}
	if len(sites) == 0 {
		if err := liteSpeedFiles(st, nil); err != nil {
			return err
		}
	}
	if len(st.changed) == 0 {
		return nil
	}
	if err := testWeb(ctx); err != nil {
		return err
	}
	return e.reloadWeb(ctx)
}

// openQuic lets UDP 443 through a firewall that somebody has set up without it. One more open port locks nobody out, so
// there is no minute to confirm it.
func (e *Engine) openQuic(ctx context.Context) error {
	e.wall.mu.Lock()
	defer e.wall.mu.Unlock()
	f, err := savedWall()
	if err != nil || !f.On || quicOpen(f.Open) {
		return err
	}
	if e.wall.timer != nil {
		return core.Conflict(core.T("New firewall rules are waiting for your word. Confirm them first.", "Yeni güvenlik duvarı kuralları onayınızı bekliyor. Önce onları onaylayın."))
	}
	f.Open = append(f.Open, core.Port{Number: 443, Proto: "udp", Note: "http3"})
	if err := putWall(ctx, f); err != nil {
		return err
	}
	return save("firewall", "rules", f)
}
