package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/builder"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/panel"
)

func sections() []section {
	return []section{
		{title: core.T("Websites", "Web siteleri"), empty: core.T("No website yet. Press n to make one.", "Henüz site yok. Oluşturmak için n'ye basın."), load: websites},
		{title: core.T("Files", "Dosyalar"), files: true, every: time.Minute},
		{title: core.Text{EN: "Apps", TR: "Apps"}, empty: core.T("No program is installed yet. Press n to install one.", "Henüz program kurulmadı. Kurmak için n'ye basın."), load: apps},
		{title: core.T("Databases", "Veritabanları"), empty: core.T("No database yet. Press n to make one.", "Henüz veritabanı yok. Oluşturmak için n'ye basın."), load: databases},
		{title: core.T("E-mail", "E-posta"), empty: core.T("No domain with mail yet. Press n to add one.", "Henüz e-postalı alan adı yok. Eklemek için n'ye basın."), load: mail},
		{title: core.T("Domains", "Alan adları"), empty: core.T("No DNS is kept here. Press n to add a domain.", "Burada tutulan DNS yok. Alan adı eklemek için n'ye basın."), load: domains},
		{title: core.Text{EN: "Cloudflare", TR: "Cloudflare"}, empty: core.T("No account is linked. Press n to enter a token.", "Bağlı hesap yok. Anahtar girmek için n'ye basın."), load: cloudDomains},
		{title: core.T("Schedule", "Zamanlama"), empty: core.T("No job yet.", "Henüz iş yok."), load: schedule},
		{title: core.T("Backups", "Yedekler"), empty: core.T("No backup yet. Press n to make one.", "Henüz yedek yok. Almak için n'ye basın."), load: backups},
		{title: core.T("Backup places", "Yedek yerleri"), empty: core.T("No place yet. Press n to add one.", "Henüz yer yok. Eklemek için n'ye basın."), load: places},
		{title: core.T("From another panel", "Başka panelden"), empty: core.T("Bring websites over from cPanel, Plesk, CyberPanel or any other server. Press n.", "cPanel, Plesk, CyberPanel ya da başka bir sunucudan site getirin. n'ye basın."), load: imports},
		{title: core.T("Notifications", "Bildirimler"), load: notices},
		{title: core.T("Accounts", "Hesaplar"), empty: core.T("No accounts yet. Press n to make one.", "Henüz hesap yok. Oluşturmak için n'ye basın."), load: accounts},
		{title: core.T("Packages", "Paketler"), empty: core.T("No packages yet. Press n to make one.", "Henüz paket yok. Oluşturmak için n'ye basın."), load: packages},
		{title: core.T("Orders", "Siparişler"), empty: core.T("No order yet. Press n to connect a shop.", "Henüz sipariş yok. Mağaza bağlamak için n'ye basın."), load: orders},
		{title: core.T("File access", "Dosya erişimi"), load: access},
		{title: core.T("Sign-in", "Giriş ayarları"), load: signin},
		{title: core.T("Team", "Ekip"), empty: core.T("You work alone here. Press n to let somebody else in.", "Burada yalnız çalışıyorsunuz. Birini içeri almak için n'ye basın."), load: team},
		{title: core.T("Extensions", "Eklentiler"), empty: core.T("No extension yet. Press n to add one.", "Henüz eklenti yok. Eklemek için n'ye basın."), load: extensions},
		{title: core.T("Servers", "Sunucular"), load: servers},
		{title: core.T("Services", "Servisler"), load: services, every: 5 * time.Second},
		{title: core.T("Doctor", "Doktor"), load: doctor},
		{title: core.T("Programs", "Programlar"), load: programs},
		{title: core.T("Panel's VPN", "Panelin VPN'i"), load: door, every: 5 * time.Second},
		{title: core.T("Virus scan", "Virüs taraması"), empty: core.T("Nothing found. Press n to scan.", "Bir şey bulunmadı. Taramak için n'ye basın."), load: scans},
		{title: core.T("AI assistant", "Yapay zekâ"), empty: core.T("No AI program is connected. Press n to connect one.", "Bağlı yapay zekâ programı yok. Bağlamak için n'ye basın."), load: helpers},
		{title: core.T("Take over", "Aktarma"), empty: core.T("For the sites of an nginx or Apache without a panel. Press n to read its settings.", "Panelsiz nginx ya da Apache siteleri için. Ayarları okumak için n'ye basın."), load: takeover()},
		{title: core.T("Work", "İşler"), empty: core.T("Nothing yet.", "Henüz bir şey yok."), load: work, every: 3 * time.Second},
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func post(c *api.Client, path string, in any) func(context.Context, map[string]string) (api.Done, error) {
	return func(ctx context.Context, _ map[string]string) (api.Done, error) { return c.Post(ctx, path, in) }
}

// words splits a list a person typed.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func yesNo(l string) []option {
	return []option{{"", core.T("no", "hayır").In(l)}, {"on", core.T("yes", "evet").In(l)}}
}

func size(n int64) string {
	f := float64(n)
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if f < 1024 {
			return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0") + " " + u
		}
		f /= 1024
	}
	return fmt.Sprintf("%.4g TB", f)
}

func when(at int64) string {
	if at == 0 {
		return "-"
	}
	return time.Unix(at, 0).Format("2006-01-02 15:04")
}

func kindName(s panel.Site, l string) string {
	switch s.Kind {
	case core.KindPHP:
		return "PHP " + s.PHP.Version
	case core.KindNode:
		return "Node.js " + s.App.Version
	case core.KindPython:
		return "Python " + s.App.Version
	case core.KindContainer:
		return s.Container.Title()
	case core.KindStatic:
		return core.T("plain files", "düz dosyalar").In(l)
	case core.KindProxy:
		return s.Proxy
	}
	return core.T("program", "program").In(l)
}

func saving(p *engine.Pictures) core.Text {
	switch {
	case p == nil:
		return core.T("The server does not answer.", "Sunucu yanıt vermiyor.")
	case p.Why != core.Text{}:
		return p.Why
	case p.Copies == 0 && p.Busy:
		return core.T("The first copies are being made.", "İlk kopyalar hazırlanıyor.")
	}
	return core.Tf("%d of %d pictures: %s → %s, %d %% less. %d are waiting.", "%d / %d resim: %s → %s, %% %d daha az. %d tanesi bekliyor.", p.Copies, p.Count, size(p.Before), size(p.After), p.Percent(), p.Left)
}

func pick(l []engine.Software, prefix string) (out []option) {
	for _, p := range l {
		out = append(out, option{strings.TrimPrefix(p.Name, prefix), p.Title})
	}
	return out
}

func websites(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var all []panel.Site
	if err := c.Get(ctx, "/sites", &all); err != nil {
		return nil, nil, nil, err
	}
	var forms struct {
		Versions map[string][]engine.Software `json:"versions"`
		Webs     engine.Web                   `json:"webs"`
		Apps     []panel.App                  `json:"apps"`
	}
	if err := c.Get(ctx, "/sites/new", &forms); err != nil {
		return nil, nil, nil, err
	}
	webs := []option{}
	for _, w := range forms.Webs.Choices {
		if !w.Paid || w.Installed {
			webs = append(webs, option{w.Name, w.Title})
		}
	}
	php := pick(forms.Versions["php"], "php-")
	var rows []row
	for _, s := range all {
		b := "/sites/" + itoa(s.ID)
		r := row{cells: []string{s.Title(), kindName(s, l), s.Web, s.Owner}}
		if s.Suspended {
			r.note = core.T("Paused", "Duraklatıldı").In(l)
		} else if s.CertError != nil {
			r.bad, r.note = true, "▲ "+s.CertError.In(l)
		} else {
			r.note = "https://" + s.Title()
		}
		if s.Watch != nil {
			r.cells = append(r.cells, upWord(s.Watch.State, l))
			if s.Watch.Failing() {
				r.bad, r.note = true, "▲ "+panel.WhyText(s.Watch).In(l)
			}
		}
		if s.Kind == core.KindPHP {
			f := []field{{key: "php", label: core.T("PHP version", "PHP sürümü"), value: s.PHP.Version, options: php}}
			if forms.Webs.Front == "nginx" {
				f = append(f, field{key: "web", label: core.T("Web server", "Web sunucusu"), value: s.Web, options: webs})
			}
			on := ""
			if s.PHP.IonCube {
				on = "on"
			}
			f = append(f, field{key: "ioncube", label: core.T("ionCube loader", "ionCube yükleyici"), value: on, options: yesNo(l)}, field{key: "memory", label: core.T("Memory for one request (MB)", "İstek başına bellek (MB)"), value: strconv.Itoa(s.PHP.Memory)})
			r.acts = append(r.acts, action{title: core.T("PHP and web server", "PHP ve web sunucusu"), fields: f, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				n, _ := strconv.Atoi(v["memory"])
				in := map[string]any{"php": map[string]any{"version": v["php"], "ioncube": v["ioncube"] == "on", "memory": n}}
				if w, ok := v["web"]; ok {
					in["web"] = w
				}
				return c.Post(ctx, b, in)
			}})
		}
		var speed []field
		if s.OpensFiles() {
			speed = append(speed, field{key: "pictures", label: core.T("Send smaller copies of the pictures (WebP, AVIF)", "Resimlerin küçük kopyalarını gönder (WebP, AVIF)"), value: map[bool]string{true: "on"}[s.Pictures], options: yesNo(l), hint: core.T("They are made in the background", "Arka planda hazırlanırlar")})
		}
		if forms.Webs.HTTP3.On {
			speed = append(speed, field{key: "http3", label: core.T("Offer HTTP/3", "HTTP/3 sun"), value: map[bool]string{false: "on"}[s.NoHTTP3], options: yesNo(l)})
		}
		if len(speed) > 0 {
			r.acts = append(r.acts, action{title: core.T("Speed", "Hız"), fields: speed, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				in := map[string]any{}
				if p, ok := v["pictures"]; ok {
					in["pictures"] = p == "on"
				}
				if h, ok := v["http3"]; ok {
					in["no_http3"] = h != "on"
				}
				return c.Post(ctx, b, in)
			}})
		}
		if s.Pictures {
			r.acts = append(r.acts, action{title: core.T("What smaller pictures save", "Küçük resimlerin kazancı"), do: func(ctx context.Context, _ map[string]string) (api.Done, error) {
				var x struct{ State panel.State }
				if err := c.Get(ctx, b, &x); err != nil {
					return api.Done{}, err
				}
				return api.Done{Message: saving(x.State.Small).In(l)}, nil
			}})
		}
		if s.Kind == core.KindContainer {
			r.acts = append(r.acts, containerActs(c, s)...)
		} else if s.Kind.App() {
			r.acts = append(r.acts, action{title: core.T("Start command", "Başlatma komutu"), fields: []field{{key: "start", label: core.T("Command", "Komut"), value: s.App.Start, hint: core.T("It listens on the port in $PORT", "$PORT içindeki portu dinler")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b, map[string]any{"app": map[string]string{"start": v["start"]}})
			}})
		}
		if s.Kind == core.KindProxy {
			r.acts = append(r.acts, action{title: core.T("Share between several addresses", "Birkaç adrese dağıt"), fields: []field{{key: "targets", label: core.T("Addresses, with a comma between them", "Adresler, aralarında virgülle"), value: strings.Join(s.Targets, ", "), hint: core.T("http://10.0.0.2:3000 3, http://10.0.0.3:3000 1", "http://10.0.0.2:3000 3, http://10.0.0.3:3000 1")}, {key: "stick", label: core.T("A visitor stays at the same address", "Ziyaretçi hep aynı adreste kalsın"), value: map[bool]string{true: "on"}[s.Stick], options: yesNo(l)}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b, map[string]any{"targets": strings.Split(v["targets"], ","), "stick": v["stick"] == "on"})
			}})
		}
		if s.Kind == core.KindStatic || s.Kind == core.KindPHP {
			r.acts = append(r.acts,
				action{title: core.T("Begin in the site builder", "Site oluşturucuda başla"), fields: []field{{key: "start", label: core.T("What for", "Ne için"), options: beginnings(l)}, {key: "name", label: core.T("Name of the website", "Web sitesinin adı")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					return c.Post(ctx, b+"/build/start", map[string]any{"start": v["start"], "name": v["name"]})
				}},
				action{title: core.T("Put the built pages online", "Kurulan sayfaları yayımla"), ask: core.T("All pages of the site builder go online, and visitors see them at once.", "Site oluşturucunun bütün sayfaları yayımlanır ve ziyaretçiler hemen görür."), do: post(c, b+"/build/publish", nil)},
				action{title: core.T("Messages from visitors", "Ziyaretçi mesajları"), do: func(ctx context.Context, _ map[string]string) (d api.Done, err error) {
					var v struct {
						Extra struct {
							Messages []builder.Message `json:"messages"`
						} `json:"extra"`
					}
					if err := c.Get(ctx, b+"/messages", &v); err != nil {
						return d, err
					}
					d.Message = core.T("No message yet", "Henüz mesaj yok").In(l)
					if all := v.Extra.Messages; len(all) > 0 {
						d.Message = core.T("The newest messages", "En yeni mesajlar").In(l)
						for _, m := range all[:min(len(all), 5)] {
							d = d.With(files.Look(m.Name)+" <"+files.Look(m.Email)+">", files.Look(strings.Join(strings.Fields(m.Text), " ")))
						}
					}
					return d, nil
				}})
		}
		r.acts = append(r.acts,
			action{title: core.T("Open a terminal here", "Burada terminal aç"), run: []string{"terminal", s.Domain}},
			action{title: core.T("Restart", "Yeniden başlat"), do: post(c, b+"/do/restart", nil)},
			action{title: core.T("Get a certificate", "Sertifika al"), do: post(c, b+"/certificate", nil)},
			action{title: core.T("Addresses and visitors", "Adresler ve ziyaretçiler"), fields: guests(s, l), do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				in := map[string]any{"hotlink": v["hotlink"] == "on", "no_robots": v["no_robots"] == "on"}
				if m, ok := v["main"]; ok {
					in["main"] = m
				}
				return c.Post(ctx, b, in)
			}},
			action{title: core.T("New redirect", "Yeni yönlendirme"), fields: []field{{key: "from", label: core.T("Old address", "Eski adres"), hint: core.T("/old, or /old/* for everything below it", "/eski ya da altındaki her şey için /eski/*")}, {key: "to", label: core.T("New address", "Yeni adres"), hint: core.T("/new or https://…; with * at the end the rest comes along", "/yeni ya da https://…; sonda * varsa kalanı da taşınır")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/redirects", map[string]any{"from": v["from"], "to": v["to"], "code": 301})
			}},
			action{title: core.T("Password for a folder", "Klasöre parola"), fields: []field{{key: "path", label: core.T("Folder", "Klasör"), hint: core.T("for instance /admin", "örneğin /yonetim")}, {key: "name", label: core.T("User name", "Kullanıcı adı")}, {key: "password", label: core.T("Password", "Parola"), secret: true}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/folders", map[string]any{"path": v["path"], "name": v["name"], "password": v["password"]})
			}},
			action{title: core.T("Countries that get in", "Girebilen ülkeler"), fields: []field{{key: "mode", label: core.T("Who may come in", "Kimler girebilsin"), value: s.Gate.Mode, options: []option{{"", core.T("everybody", "herkes").In(l)}, {core.GateOnly, core.T("only these countries", "yalnızca bu ülkeler").In(l)}, {core.GateNot, core.T("everybody but these countries", "bu ülkeler dışında herkes").In(l)}}}, {key: "lands", label: core.T("Countries", "Ülkeler"), value: strings.Join(s.Gate.Lands, ", "), hint: core.T("their two letters: TR, DE", "iki harfli kodları: TR, DE")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/gate", map[string]any{"mode": v["mode"], "lands": words(v["lands"])})
			}},
			action{title: core.T("Rule for visitors", "Ziyaretçi kuralı"), fields: []field{{key: "do", label: core.T("What happens", "Ne olsun"), options: []option{{"block", core.T("stop them", "durdur").In(l)}, {"allow", core.T("let them in", "içeri al").In(l)}}}, {key: "path", label: core.T("Page or folder", "Sayfa ya da klasör"), hint: core.T("for instance /wp-login.php; empty means all", "örneğin /wp-login.php; boş, hepsi demektir")}, {key: "from", label: core.T("From where", "Nereden"), hint: core.T("addresses, networks or countries; empty means everybody", "adresler, ağlar ya da ülkeler; boş, herkes demektir")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/gate/rules", map[string]any{"do": v["do"], "path": v["path"], "from": words(v["from"])})
			}},
			action{title: core.T("Rule for an address", "Adres kuralı"), fields: []field{{key: "how", label: core.T("For which address", "Hangi adres için"), options: []option{{"same", core.T("exactly this one", "tam olarak bu").In(l)}, {"begins", core.T("all that begin with", "şöyle başlayanlar").In(l)}, {"ends", core.T("all that end with", "şöyle bitenler").In(l)}, {"like", core.T("all that fit a pattern", "şu kalıba uyanlar").In(l)}}}, {key: "path", label: core.T("Address", "Adres"), hint: core.T("/old-page, without the domain", "/eski-sayfa, alan adı olmadan")}, {key: "code", label: core.T("What happens", "Ne olsun"), options: []option{{"301", core.T("send on, for good", "kalıcı olarak yönlendir").In(l)}, {"302", core.T("send on, for now", "şimdilik yönlendir").In(l)}, {"0", core.T("open another page", "başka sayfa aç").In(l)}, {"403", core.T("refuse", "reddet").In(l)}, {"410", core.T("say that it is gone", "kaldırıldı de").In(l)}}}, {key: "to", label: core.T("Where to", "Nereye"), hint: core.T("empty when it is refused", "reddediliyorsa boş")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				n, _ := strconv.Atoi(v["code"])
				return c.Post(ctx, b+"/rules/move", map[string]any{"how": v["how"], "path": v["path"], "code": n, "to": v["to"]})
			}},
			action{title: core.T("Ready rule for addresses", "Hazır adres kuralı"), fields: []field{{key: "name", label: core.T("Rule", "Kural"), options: readyRules(s.Kind, l)}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/rules/ready", map[string]any{"name": v["name"]})
			}},
			action{title: core.T("Follow the .htaccess file", ".htaccess dosyasını takip et"), fields: []field{{key: "do", label: core.T("Rules in the file work here, too", "Dosyadaki kurallar burada da çalışsın"), options: []option{{"follow", core.T("yes", "evet").In(l)}, {"unfollow", core.T("no", "hayır").In(l)}}}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/rules/do/"+v["do"], nil)
			}},
			action{title: core.T("Take over the .htaccess file", ".htaccess dosyasını aktar"), ask: core.T("The rules of the .htaccess file in this site become rules of the panel. What cannot be translated stays away.", "Bu sitedeki .htaccess dosyasının kuralları panelin kuralları olur. Çevrilemeyen satırlar aktarılmaz."), do: post(c, b+"/rules/read", map[string]any{"found": true, "take": true})},
			action{title: core.T("Make a backup", "Yedek al"), do: post(c, "/backups", map[string]int64{"site": s.ID})},
			action{title: core.T("Look whether it is up", "Açık mı diye bak"), do: post(c, b+"/watch/now", nil)},
			action{title: core.T("How it is watched", "Nasıl izleniyor"), fields: watchForm(s, l), do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				n, _ := strconv.Atoi(v["every"])
				in := map[string]any{"every": n}
				for _, k := range []string{"path", "word"} { // an empty field stays as it is
					if v[k] != "" {
						in[k] = v[k]
					}
				}
				return c.Post(ctx, b+"/watch", in)
			}},
			action{title: core.T("Repair files, rights and its program", "Dosyaları, izinleri ve programını onar"), ask: core.T("Gives files back to their customer, lets the site read them and starts its program. Nothing is deleted.", "Dosyaları müşterisine geri verir, sitenin onları okumasını sağlar ve programını başlatır. Hiçbir şey silinmez."), do: post(c, b+"/doctor", map[string]any{"ids": []string{}})},
			action{title: core.T("Run a command", "Komut çalıştır"), fields: []field{{key: "command", label: core.T("Command", "Komut")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/run", map[string]string{"command": v["command"]})
			}})
		r.acts = append(r.acts, cloudOf(c, s)...)
		if s.Git.URL != "" {
			r.acts = append(r.acts, action{title: core.T("Update from git", "Git'ten güncelle"), do: post(c, b+"/deploy", nil)})
		}
		r.acts = append(r.acts, action{title: core.T("Delete…", "Sil…"), ask: core.Tf("%s, its files and its databases are deleted. They cannot come back.", "%s, dosyaları ve veritabanlarıyla silinir. Geri gelmez.", s.Title()), do: post(c, b+"/remove", map[string]any{"confirm": s.Domain, "files": true, "databases": true})})
		rows = append(rows, r)
	}
	kinds := []option{{"php", "PHP"}, {"node", "Node.js"}, {"python", "Python"}, {"static", core.T("plain files", "düz dosyalar").In(l)}, {"other", core.T("another program", "başka program").In(l)}}
	apps := []option{{"", core.T("nothing, I bring my own files", "hiçbiri, dosyaları ben getireceğim").In(l)}}
	for _, a := range forms.Apps {
		apps = append(apps, option{a.Name, a.Title})
	}
	news := []action{{title: core.T("New website", "Yeni web sitesi"), fields: []field{{key: "domain", label: core.T("Domain", "Alan adı"), hint: core.T("example.com", "ornek.com")}, {key: "app", label: core.T("Install a program", "Program kur"), options: apps}, {key: "kind", label: core.T("Runs on", "Çalıştığı dil"), options: kinds}, {key: "php", label: core.T("PHP version", "PHP sürümü"), value: "8.4", options: php}},
		do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			in := panel.NewSite{Domain: v["domain"], WWW: strings.Count(v["domain"], ".") == 1, Kind: core.Kind(v["kind"]), App: v["app"]}
			if a, ok := panel.AppByName(in.App); ok {
				in.Kind = a.Kind
			}
			if in.Kind == core.KindPHP {
				in.Version = v["php"]
			}
			return c.Post(ctx, "/sites", in)
		}}, newContainer(c)}
	return []string{core.T("site", "site").In(l), core.T("runs on", "tür").In(l), "web", core.T("owner", "sahip").In(l)}, rows, news, nil
}

// readyRules are the rules somebody can add with one choice.
func readyRules(k core.Kind, l string) (out []option) {
	for _, r := range core.RulesReady {
		if len(r.Kinds) == 0 || slices.Contains(r.Kinds, k) {
			out = append(out, option{r.Name, r.Title.In(l)})
		}
	}
	return out
}

// guests are the settings of a site that say who comes in and by which address.
func guests(s panel.Site, l string) (out []field) {
	on := map[bool]string{true: "on"}
	if s.Main != "" || s.Other() != "" {
		out = append(out, field{key: "main", label: core.T("One address for everybody", "Herkes için tek adres"), value: s.Main, options: []option{{"", core.T("both stay", "ikisi de kalsın").In(l)}, {"bare", core.T("without www", "www'siz").In(l)}, {"www", core.T("with www", "www'li").In(l)}}})
	}
	return append(out, field{key: "hotlink", label: core.T("Other websites may not show my pictures", "Başka siteler görsellerimi gösteremesin"), value: on[s.Hotlink], options: yesNo(l)},
		field{key: "no_robots", label: core.T("Keep search engines away", "Arama motorları uzak dursun"), value: on[s.NoRobots], options: yesNo(l)})
}

func dataRights(l string) []option {
	return []option{{panel.AccessRead, core.T("only read", "yalnızca okur").In(l)}, {panel.AccessAll, core.T("change everything", "her şeyi değiştirir").In(l)}}
}

func databases(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Databases []panel.Database `json:"databases"`
		Kinds     []core.DBKind    `json:"kinds"`
		Caches    []core.Cache     `json:"caches"`
	}
	if err := c.Get(ctx, "/databases", &v); err != nil {
		return nil, nil, nil, err
	}
	kinds := []option{}
	for _, k := range v.Kinds {
		kinds = append(kinds, option{k.Name, k.Title})
	}
	var rows []row
	for _, d := range v.Databases {
		b := "/databases/" + itoa(d.ID)
		rows = append(rows, row{cells: []string{d.Name, d.Engine, d.Login, size(d.Size), d.Owner}, acts: []action{
			{title: core.T("Address for phpMyAdmin or Adminer", "phpMyAdmin ya da Adminer için adres"), do: post(c, b+"/open", nil)},
			{title: core.T("New password", "Yeni parola"), do: post(c, b+"/password", map[string]string{"password": ""})},
			{title: core.T("One more user", "Bir kullanıcı daha"), fields: []field{{key: "name", label: core.T("Name", "Ad")}, {key: "access", label: core.T("Rights", "Yetki"), options: dataRights(l)}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/users", panel.NewDataUser{Name: v["name"], Access: v["access"]})
			}},
			{title: core.T("Delete…", "Sil…"), ask: core.Tf("The database %s is deleted with all its data.", "%s veritabanı bütün verileriyle silinir.", d.Name), do: post(c, b+"/remove", map[string]string{"confirm": d.Name})},
		}})
		for _, x := range d.Users {
			may, other, next := core.T("everything", "her şey"), core.T("Let it only read", "Yalnızca okusun"), panel.AccessRead
			if x.Read {
				may, other, next = core.T("only read", "yalnızca okur"), core.T("Let it change things too", "Değiştirebilsin"), panel.AccessAll
			}
			rows = append(rows, row{cells: []string{"  ↳ " + d.Name, may.In(l), x.Name, "", ""}, acts: []action{
				{title: core.T("New password", "Yeni parola"), do: post(c, b+"/password", map[string]string{"name": x.Name})},
				{title: other, do: post(c, b+"/users/access", panel.NewDataUser{Name: x.Name, Access: next})},
				{title: core.T("Delete…", "Sil…"), ask: core.Tf("Programs that sign in as %s stop working. The data stays.", "%s ile giriş yapan programlar durur. Veriler kalır.", x.Name), do: post(c, b+"/users/remove", panel.NewDataUser{Name: x.Name})},
			}})
		}
	}
	for i, x := range v.Caches {
		k := core.CacheKinds[i]
		r := row{cells: []string{k.Title, core.T("fast memory", "hızlı bellek").In(l), "", "", ""}, note: k.Note.In(l)}
		set := func(ctx context.Context, v map[string]string) (api.Done, error) {
			mb, err := strconv.Atoi(strings.TrimSpace(v["memory"]))
			if err != nil || mb < 1 {
				return api.Done{}, core.Bad("memory", core.T("Write the memory as a number of MB.", "Belleği MB olarak bir sayıyla yazın."))
			}
			return c.Post(ctx, "/databases/cache", map[string]any{"name": k.Name, "memory": mb})
		}
		switch {
		case x.Memory > 0:
			r.cells[3], r.note = strconv.Itoa(x.Memory)+" MB", k.Env+"="+x.URL
			r.acts = []action{{title: core.T("Switch off…", "Kapat…"), ask: core.Tf("Your sites lose %s and start anew for a moment.", "Siteleriniz %s belleğini kaybeder ve kısa bir an yeniden başlar.", k.Title), do: post(c, "/databases/cache", map[string]any{"name": k.Name, "memory": 0})}}
		case x.Installed:
			r.acts = []action{{title: core.T("Switch on", "Aç"), fields: []field{{key: "memory", label: core.T("Memory in MB", "Bellek (MB)"), value: "64"}}, do: set}}
		default:
			continue
		}
		rows = append(rows, r)
	}
	news := []action{{title: core.T("New database", "Yeni veritabanı"), fields: []field{{key: "name", label: core.T("Name", "Ad")}, {key: "engine", label: core.T("Kind", "Tür"), options: kinds}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, "/databases", panel.NewDatabase{Name: v["name"], Engine: v["engine"]})
	}}}
	return []string{core.T("name", "ad").In(l), core.T("kind", "tür").In(l), core.T("user", "kullanıcı").In(l), core.T("size", "boyut").In(l), core.T("owner", "sahip").In(l)}, rows, news, nil
}

func domainForm(c *api.Client, path string, title core.Text) action {
	return action{title: title, fields: []field{{key: "domain", label: core.T("Domain", "Alan adı")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, path, map[string]string{"domain": v["domain"]})
	}}
}

func domains(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	var v struct {
		Zones    []panel.Zone `json:"zones"`
		Template bool         `json:"template"` // may change what new domains begin with
		Second   bool         `json:"second"`
	}
	if err := c.Get(ctx, "/dns", &v); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, z := range v.Zones {
		b := "/dns/" + itoa(z.ID)
		rows = append(rows, row{cells: []string{core.ShowDomain(z.Name), map[bool]string{true: "DNSSEC"}[z.DNSSEC], z.Owner}, acts: []action{
			{title: core.T("New record", "Yeni kayıt"), fields: recordFields(core.Record{Name: "@", Type: "A", Prio: 10, TTL: 3600}), do: saveRecord(c, b+"/records", 0)},
			{title: core.T("Records and name servers", "Kayıtlar ve ad sunucuları"), run: []string{"dns", "show", z.Name, "--wait"}},
			{title: core.T("Take over from the name servers that answer now", "Şu an yanıt veren ad sunucularından aktar"), run: []string{"dns", "import", z.Name, "--ask", "--wait"}},
			{title: core.T("Take over from a zone file", "Bölge dosyasından aktar"), fields: []field{{key: "file", label: core.T("File on this server", "Bu sunucudaki dosya"), hint: core.T("/root/example.com.zone", "/root/ornek.com.zone")}}, line: func(v map[string]string) []string {
				return []string{"dns", "import", z.Name, "--wait", v["file"]}
			}},
			{title: core.T("DNSSEC on or off", "DNSSEC aç ya da kapat"), do: post(c, b+"/dnssec", map[string]bool{"on": !z.DNSSEC})},
			{title: core.T("Delete…", "Sil…"), ask: core.Tf("This server stops answering for %s.", "Bu sunucu %s için yanıt vermeyi bırakır.", core.ShowDomain(z.Name)), do: post(c, b+"/remove", map[string]string{"confirm": z.Name})},
		}})
		for _, r := range z.Records {
			v := r.Value
			if r.Prio > 0 {
				v = strconv.Itoa(r.Prio) + " " + v
			}
			rows = append(rows, row{cells: []string{"  " + r.Name, r.Type, v}, acts: []action{
				{title: core.T("Change", "Değiştir"), fields: recordFields(r), do: saveRecord(c, b+"/records", r.ID)},
				{title: core.T("Delete…", "Sil…"), ask: core.T("Delete this record?", "Bu kayıt silinsin mi?"), do: post(c, b+"/records/"+itoa(r.ID)+"/remove", nil)}}})
		}
	}
	news := []action{domainForm(c, "/dns", core.T("Add a domain", "Alan adı ekle"))}
	if v.Template {
		news = append(news, action{title: core.T("What new domains begin with", "Yeni alan adları neyle başlar"), run: []string{"dns", "template", "--wait"}},
			action{title: core.T("Add a line to it", "Buna bir satır ekle"), fields: recordFields(core.Record{Name: "www", Type: "A", Value: "{{ip}}", Prio: 10, TTL: 3600}), do: saveRecord(c, "/dns/template", 0)})
	}
	if v.Second {
		news = append(news, action{title: core.T("Second name servers", "İkinci ad sunucuları"), run: []string{"dns", "second", "--wait"}},
			action{title: core.T("Add a second name server", "İkinci ad sunucusu ekle"), fields: []field{{key: "server", label: core.T("Server of this panel", "Bu panelin sunucusu"), hint: core.T("its number; empty for one of somebody else", "numarası; başkasına ait olan için boş")}, {key: "address", label: core.T("Or its IP address", "Ya da IP adresi")}, {key: "name", label: core.T("Its name", "Adı"), hint: core.T("ns2.example.com", "ns2.ornek.com")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				in := panel.NewSecond{Address: v["address"], Name: v["name"]}
				in.Server, _ = strconv.ParseInt(v["server"], 10, 64)
				return c.Post(ctx, "/dns/second", in)
			}})
	}
	return nil, rows, news, nil
}

func recordFields(r core.Record) []field {
	kinds := []option{}
	for _, k := range dns.Kinds {
		x := []rune(k.Example)
		if len(x) > 40 {
			x = append(x[:39], '…')
		}
		kinds = append(kinds, option{k.Name, k.Name + "  " + string(x)})
	}
	return []field{{key: "name", label: core.T("Name", "Ad"), value: r.Name, hint: core.T("@ is the domain itself", "@ alan adının kendisidir")},
		{key: "type", label: core.T("Kind, with an example", "Tür, örneğiyle"), value: r.Type, options: kinds},
		{key: "value", label: core.T("Value", "Değer"), value: r.Value},
		{key: "prio", label: core.T("Priority, only for MX and SRV", "Öncelik, yalnızca MX ve SRV için"), value: strconv.Itoa(r.Prio)},
		{key: "ttl", label: core.T("Remembered for, in seconds", "Kaç saniye hatırlansın"), value: strconv.Itoa(cmp.Or(r.TTL, 3600))}}
}

func saveRecord(c *api.Client, path string, id int64) func(context.Context, map[string]string) (api.Done, error) {
	return func(ctx context.Context, v map[string]string) (api.Done, error) {
		r := core.Record{ID: id, Name: v["name"], Type: v["type"], Value: v["value"]}
		r.TTL, _ = strconv.Atoi(v["ttl"])
		if r.Type == "MX" || r.Type == "SRV" {
			r.Prio, _ = strconv.Atoi(v["prio"])
		}
		return c.Post(ctx, path, r)
	}
}

func schedule(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Jobs  []panel.Job  `json:"jobs"`
		Sites []panel.Site `json:"sites"`
	}
	if err := c.Get(ctx, "/cron", &v); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, j := range v.Jobs {
		b := "/cron/" + itoa(j.ID)
		r := row{cells: []string{core.ShowDomain(j.Domain), j.When, j.Command}, acts: []action{
			{title: core.T("Run now", "Şimdi çalıştır"), do: post(c, b+"/run", nil)},
			{title: core.T("Delete…", "Sil…"), ask: core.T("Delete this job?", "Bu iş silinsin mi?"), do: post(c, b+"/remove", nil)}}}
		if j.Last != nil {
			r.note = core.T("last", "son").In(l) + ": " + when(j.Last.At)
			r.bad = !j.Last.OK && !j.Last.Running
		}
		rows = append(rows, r)
	}
	if len(v.Sites) == 0 {
		return nil, rows, nil, nil
	}
	list := []option{}
	for _, s := range v.Sites {
		list = append(list, option{itoa(s.ID), s.Title()})
	}
	return []string{core.T("site", "site").In(l), core.T("when", "zaman").In(l), core.T("command", "komut").In(l)}, rows, []action{{title: core.T("New job", "Yeni iş"), fields: []field{{key: "site", label: core.T("Website", "Web sitesi"), options: list}, {key: "when", label: core.T("When", "Zaman"), value: "0 3 * * *", hint: core.T("minute hour day month weekday", "dakika saat gün ay haftanın günü")}, {key: "command", label: core.T("Command", "Komut")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		id, _ := strconv.ParseInt(v["site"], 10, 64)
		return c.Post(ctx, "/cron", core.Job{Site: id, When: v["when"], Command: v["command"]})
	}}}, nil
}

func accounts(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		People []panel.User `json:"people"`
		Plans  []panel.Plan `json:"plans"`
		moving
	}
	if err := c.Get(ctx, "/customers", &v); err != nil {
		return nil, nil, nil, err
	}
	names, plans := map[int64]string{}, []option{}
	for _, p := range v.Plans {
		names[p.ID] = p.Name
		plans = append(plans, option{p.Role + " " + itoa(p.ID), p.Name})
	}
	roles := map[string]string{panel.Admin: core.T("administrator", "yönetici").In(l), panel.Reseller: core.T("reseller", "bayi").In(l), panel.Customer: core.T("customer", "müşteri").In(l)}
	var rows []row
	for _, p := range v.People {
		b := "/customers/" + itoa(p.ID)
		r := row{cells: []string{p.Email, p.Name, roles[p.Role], names[p.Plan], map[bool]string{true: core.T("paused", "duraklatıldı").In(l), false: "●"}[p.Suspended]}}
		if p.Role != panel.Admin {
			if panel.ExtraText(p.Extra, l) != "" {
				r.cells[3] += " +"
			}
			r.acts = append(r.acts, more(c, p, b))
		}
		if p.Role == panel.Reseller {
			r.acts = append(r.acts, look(c, p.ID))
		}
		if p.Over && !p.Suspended {
			r.cells[4] = core.T("traffic used up", "trafik bitti").In(l)
			r.acts = append(r.acts, action{title: core.T("Open the sites until the end of the month", "Siteleri ay sonuna kadar aç"), do: post(c, b+"/traffic", nil)})
		}
		if p.Suspended {
			r.acts = append(r.acts, action{title: core.T("Switch on again", "Yeniden aç"), do: post(c, b+"/pause", map[string]bool{"on": false})})
		} else {
			r.acts = append(r.acts, action{title: core.T("Pause", "Duraklat"), ask: core.Tf("The sites of %s show a notice. Nothing is deleted.", "%s hesabının siteleri bir bildirim gösterir. Hiçbir şey silinmez.", p.Email), do: post(c, b+"/pause", map[string]bool{"on": true})})
		}
		if p.Role != panel.Admin {
			title := core.T("Switch the terminal on", "Terminale izin ver")
			if p.Limits.Shell {
				title = core.T("Switch the terminal off", "Terminali kapat")
			}
			r.acts = append(r.acts, action{title: title, do: post(c, b+"/terminal", map[string]bool{"on": !p.Limits.Shell})})
		}
		r.acts = append(r.acts, action{title: core.T("Open a terminal as this person", "Bu kişi olarak terminal aç"), run: []string{"terminal", "--account", p.Email}})
		r.acts = append(r.acts, v.actions(c, &p, b)...)
		r.acts = append(r.acts, action{title: core.T("Delete…", "Sil…"), ask: core.Tf("%s is deleted with all websites, databases and mailboxes. The backups stay.", "%s bütün siteleri, veritabanları ve posta kutularıyla silinir. Yedekler kalır.", p.Email), do: post(c, b+"/remove", map[string]string{"confirm": p.Account})})
		rows = append(rows, r)
	}
	var news []action
	if len(plans) > 0 {
		news = []action{{title: core.T("New account", "Yeni hesap"), fields: []field{{key: "email", label: core.T("E-mail", "E-posta")}, {key: "name", label: core.T("Name or company", "Ad ya da şirket")}, {key: "plan", label: core.T("Package", "Paket"), options: plans}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			role, id, _ := strings.Cut(v["plan"], " ")
			n, _ := strconv.ParseInt(id, 10, 64)
			return c.Post(ctx, "/customers", panel.NewPerson{Email: v["email"], Name: v["name"], Role: role, Plan: n, Locale: l})
		}}}
	}
	return []string{core.T("e-mail", "e-posta").In(l), core.T("name", "ad").In(l), core.T("kind", "tür").In(l), core.T("package", "paket").In(l), ""}, rows, news, nil
}

// more is the form for what one account has on top of its package.
func more(c *api.Client, p panel.User, at string) action {
	var in []field
	for _, f := range panel.Fields {
		if f.Key == "customers" && p.Role != panel.Reseller {
			continue
		}
		x := field{key: f.Key, label: unitOf(f), hint: core.T("Added to the package. Empty means nothing more.", "Pakete eklenir. Boş bırakırsanız fazlası olmaz.")}
		if n := f.Of(p.Extra); n > 0 {
			x.value = strconv.Itoa(n)
		}
		in = append(in, x)
	}
	for _, r := range panel.Switches {
		in = append(in, field{key: r.Key, label: r.Title, value: map[bool]string{true: "on"}[r.Of(p.Extra)], options: yesNo(c.Locale)})
	}
	return action{title: core.T("Give more than the package", "Paketinden fazlasını ver"), fields: in, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		out := map[string]any{}
		for _, f := range panel.Fields {
			s, ok := v[f.Key]
			if !ok {
				continue
			}
			out[f.Key] = 0
			if strings.TrimSpace(s) != "" {
				n, err := f.Read(s)
				if err != nil {
					return api.Done{}, err
				}
				out[f.Key] = n
			}
		}
		for _, r := range panel.Switches {
			out[r.Key] = v[r.Key] == "on"
		}
		return c.Post(ctx, at+"/extra", out)
	}}
}

// unitOf is the title of a limit with what it is counted in.
func unitOf(f panel.Field) core.Text {
	if f.Unit == "" {
		return f.Title
	}
	return core.Tf("%s (%s)", "%s (%s)", f.Title, f.Unit)
}

func offHint() core.Text {
	var all []string
	for _, p := range panel.Features {
		all = append(all, p.Key)
	}
	s := strings.Join(all, ", ")
	return core.Tf("Any of %s", "Şunlardan seçin: %s", s)
}

func packages(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Plans []panel.Plan `json:"plans"`
	}
	if err := c.Get(ctx, "/plans", &v); err != nil {
		return nil, nil, nil, err
	}
	// The same form makes and changes a package.
	form := func(p panel.Plan) []field {
		on := map[bool]string{true: "on"}
		out := []field{{key: "name", label: core.T("Name", "Ad"), value: p.Name}}
		if p.ID == 0 {
			out = append(out, field{key: "role", label: core.T("For", "Kimin için"), options: []option{{panel.Customer, core.T("customers", "müşteriler").In(l)}, {panel.Reseller, core.T("resellers", "bayiler").In(l)}}})
		}
		for _, f := range panel.Fields {
			hint := core.T("Empty means no limit.", "Boş bırakırsanız sınırsız olur.")
			x := field{key: f.Key, label: unitOf(f), hint: hint}
			if n := f.Of(p.Limits); n >= 0 {
				x.value = strconv.Itoa(n)
			}
			out = append(out, x)
		}
		if p.Role == panel.Reseller {
			out = append(out, field{key: "addresses", label: core.T("Own addresses of the panel", "Panel için kendi adresleri"), value: on[p.Limits.Addresses], options: yesNo(l)})
		}
		out = append(out, field{key: "off", label: core.T("Parts it does not have", "Olmayan bölümler"), hint: offHint(), value: strings.Join(p.Limits.Off, ", ")})
		return append(out, field{key: "apps", label: core.T("Node.js, Python and other programs", "Node.js, Python ve diğer programlar"), value: on[p.Limits.Apps], options: yesNo(l)}, field{key: "shell", label: core.T("Command line over SSH", "SSH ile komut satırı"), value: on[p.Limits.Shell], options: yesNo(l)}, field{key: "soft", label: core.T("Sites stay open when the traffic is used up", "Trafik bitince siteler açık kalsın"), value: on[p.Limits.Soft], options: yesNo(l)})
	}
	save := func(p panel.Plan, at string) func(context.Context, map[string]string) (api.Done, error) {
		return func(ctx context.Context, v map[string]string) (api.Done, error) {
			p.Name, p.Limits.Apps, p.Limits.Shell, p.Limits.Soft = v["name"], v["apps"] == "on", v["shell"] == "on", v["soft"] == "on"
			p.Limits.Off = words(v["off"])
			if _, ok := v["addresses"]; ok {
				p.Limits.Addresses = v["addresses"] == "on"
			}
			if r, ok := v["role"]; ok {
				p.Role = r
			}
			for _, f := range panel.Fields {
				n, err := f.Read(v[f.Key])
				if err != nil {
					return api.Done{}, err
				}
				f.Set(&p.Limits, n)
			}
			return c.Post(ctx, at, p)
		}
	}
	head := []string{core.T("package", "paket").In(l), core.T("accounts", "hesap").In(l)}
	shown := []string{"disk", "ram", "cpu", "traffic", "iops", "io"} // the others are in the form
	for _, f := range panel.Fields {
		if f.Key == "iops" {
			head = append(head, f.Unit)
		} else if slices.Contains(shown, f.Key) {
			head = append(head, f.Title.In(l))
		}
	}
	var rows []row
	for _, p := range v.Plans {
		at := "/plans/" + itoa(p.ID)
		r := row{cells: []string{p.Name, strconv.Itoa(p.People)}}
		for _, f := range panel.Fields {
			if slices.Contains(shown, f.Key) {
				r.cells = append(r.cells, strings.TrimSuffix(f.Show(f.Of(p.Limits), l), " IOPS"))
			}
		}
		if len(p.Limits.Off) > 0 {
			r.note = core.T("without", "olmadan").In(l) + " " + strings.Join(p.Limits.Off, ", ")
		}
		r.acts = []action{{title: core.T("Change", "Değiştir"), fields: form(p), do: save(p, at)}, {title: core.T("Delete…", "Sil…"), ask: core.Tf("Delete the package %s?", "%s paketi silinsin mi?", p.Name), do: post(c, at+"/remove", nil)}}
		rows = append(rows, r)
	}
	first := panel.Plan{Role: panel.Customer}
	first.Limits.Apps = true
	for _, f := range panel.Fields {
		f.Set(&first.Limits, f.Standard)
	}
	return head, rows, []action{{title: core.T("New package", "Yeni paket"), fields: form(first), do: save(first, "/plans")}}, nil
}

type server struct {
	panel.Server
	State struct {
		Away     string                `json:"away"`
		Info     engine.Info           `json:"info"`
		Hour     []engine.Sample       `json:"hour"`
		Services []engine.ServiceState `json:"services"`
		Web      engine.Web            `json:"web"`
	}
}

func servers(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var all []server
	if err := c.Get(ctx, "/servers", &all); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, s := range all {
		b := "/servers/" + itoa(s.ID)
		r := row{cells: []string{s.Name, s.State.Info.OS, s.State.Web.Front, "", ""}}
		if n := len(s.State.Hour); n > 0 {
			x := s.State.Hour[n-1]
			r.cells[3], r.cells[4] = fmt.Sprintf("%.0f %%", x.CPU), size(x.Memory)+" / "+size(x.MemTotal)
			r.note = core.T("disk", "disk").In(l) + " " + size(x.Disk) + " / " + size(x.DiskAll)
		}
		if s.State.Away != "" {
			r.bad, r.note = true, "▲ "+s.State.Away
		}
		webs := []option{}
		for _, w := range s.State.Web.Choices {
			t := w.Title
			if w.Name == "nginx" {
				t = core.T("Nginx, together with others", "Nginx, diğerleriyle birlikte").In(l)
			}
			webs = append(webs, option{w.Name, t})
		}
		if len(webs) > 0 {
			r.acts = append(r.acts, action{title: core.T("Change the web server", "Web sunucusunu değiştir"), ask: core.T("All sites are away for a few seconds.", "Bütün siteler birkaç saniye kapalı kalır."), fields: []field{{key: "front", label: core.T("Web server", "Web sunucusu"), value: s.State.Web.Front, options: webs}, {key: "key", label: core.T("Licence key, only for LiteSpeed Enterprise", "Lisans anahtarı, yalnızca LiteSpeed Enterprise için")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, b+"/web", map[string]string{"front": v["front"], "key": v["key"]})
			}})
		}
		r.acts = append(r.acts, action{title: core.T("Open a terminal as root", "Root olarak terminal aç"), run: []string{"terminal", "--server", itoa(s.ID)}})
		if h := s.State.Web.HTTP3; h.Can {
			t := core.T("Switch HTTP/3 off", "HTTP/3'ü kapat")
			if !h.On {
				t = core.T("Switch HTTP/3 on", "HTTP/3'ü aç")
			}
			r.acts = append(r.acts, action{title: t, do: post(c, b+"/http3", map[string]bool{"on": !h.On})})
		}
		if s.State.Away == "" {
			r.acts = append(r.acts,
				action{title: core.T("The last 30 days", "Son 30 gün"), told: true, do: lately(c, b)},
				action{title: core.T("When it warns…", "Ne zaman uyarır…"), fields: []field{{key: "disk", label: core.T("Disk, percent (empty: as it is, 0: never)", "Disk, yüzde (boş: olduğu gibi, 0: hiçbir zaman)")}, {key: "memory", label: core.T("Memory, for a quarter of an hour", "Bellek, on beş dakika boyunca")}, {key: "cpu", label: core.T("Processor, for a quarter of an hour", "İşlemci, on beş dakika boyunca")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
					in := map[string]int{}
					for k, s := range v {
						if s = strings.Trim(s, "% "); s != "" {
							n, err := strconv.Atoi(s)
							if err != nil {
								return api.Done{}, core.Bad(k, core.T("Write a number.", "Bir sayı yazın."))
							}
							in[k] = n
						}
					}
					return c.Post(ctx, b+"/levels", in)
				}},
				action{title: core.T("Install the security updates", "Güvenlik güncellemelerini kur"), do: post(c, b+"/updates/install", map[string]bool{"safety": true})},
				action{title: core.T("Install all updates…", "Bütün güncellemeleri kur…"), ask: core.T("Services restart for a moment.", "Servisler kısa süre yeniden başlar."), do: post(c, b+"/updates/install", map[string]bool{"safety": false})},
				action{title: core.T("Newest version of the panel…", "Panelin en yeni sürümü…"), ask: core.T("The panel is away for a few seconds, the websites keep running.", "Panel birkaç saniye kapalı kalır, web siteleri çalışmaya devam eder."), do: post(c, b+"/updates/self", nil)})
		}
		var more []row
		var m struct {
			Settings panel.MailServer `json:"settings"`
		}
		if s.State.Away == "" && c.Get(ctx, b+"/mail", &m) == nil {
			r.acts = append(r.acts, serverMail(c, b, m.Settings), sendThrough(c, b+"/out", m.Settings.Out), findLetter(c, b), whoSends(c, b), ownLimit(c, b))
			more = stopped(ctx, c, b)
		}
		r.acts = append(r.acts, action{title: core.T("Restart the server…", "Sunucuyu yeniden başlat…"), ask: core.T("All sites are away for a minute or two.", "Bütün siteler bir iki dakika kapalı kalır."), do: post(c, b+"/reboot", nil)})
		rows = append(append(rows, r), more...)
	}
	return []string{core.T("name", "ad").In(l), "os", "web", core.T("processor", "işlemci").In(l), core.T("memory", "bellek").In(l)}, rows, []action{{title: core.T("Add a server", "Sunucu ekle"), fields: []field{{key: "name", label: core.T("Name", "Ad")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
		return c.Post(ctx, "/servers", map[string]string{"name": v["name"]})
	}}}, nil
}

// lately tells in a few lines how a server did.
func lately(c *api.Client, at string) func(context.Context, map[string]string) (api.Done, error) {
	return func(ctx context.Context, _ map[string]string) (d api.Done, err error) {
		var v struct {
			History engine.History `json:"history"`
			Levels  panel.Levels   `json:"levels"`
			Away    *core.Text     `json:"away"`
		}
		if err := c.Get(ctx, at+"/load?days=30", &v); err != nil {
			return d, err
		}
		if v.Away != nil {
			return d, core.Conflict(*v.Away)
		}
		l, h := c.Locale, v.History
		say := func(name core.Text, value string) { d.Show = append(d.Show, api.Shown{Name: name.In(l), Value: value}) }
		if len(h.List) == 0 {
			say(core.T("The last 30 days", "Son 30 gün"), core.T("Nothing is written down yet.", "Henüz bir şey kaydedilmedi.").In(l))
			return d, nil
		}
		end := h.List[len(h.List)-1]
		moment := func(n int64) string { return time.Unix(n, 0).Format("2006-01-02 15:04") }
		say(core.T("Processor", "İşlemci"), core.Tf("%.0f %% on average, busiest %s: %.0f %%", "ortalama %%%.0f, en yoğun %s: %%%.0f", h.CPU, moment(h.Most.At), h.Most.Peak).In(l))
		say(core.T("Memory", "Bellek"), core.Tf("%s of %s on average, fullest %s: %s", "ortalama %s / %s, en dolu %s: %s", size(h.Memory), size(end.MemTotal), moment(h.Tight.At), size(h.Tight.Memory)).In(l))
		disk := size(end.Disk) + " / " + size(end.DiskAll)
		if h.Full > 0 {
			disk += ", " + core.Tf("full in about %d days if it goes on like this", "böyle giderse yaklaşık %d günde dolar", h.Full).In(l)
		}
		say(core.T("Disk", "Disk"), disk)
		say(core.T("Traffic", "Trafik"), core.Tf("%s in, %s out", "%s geldi, %s gitti", size(h.In), size(h.Out)).In(l))
		level := func(n int) string {
			if n == 0 {
				return core.T("never", "hiçbir zaman").In(l)
			}
			return strconv.Itoa(n) + " %"
		}
		say(core.T("It warns at", "Uyarır"), core.Tf("disk %s, memory %s, processor %s", "disk %s, bellek %s, işlemci %s", level(v.Levels.Disk), level(v.Levels.Memory), level(v.Levels.CPU)).In(l))
		return d, nil
	}
}

func services(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	var all []server
	if err := c.Get(ctx, "/servers", &all); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, s := range all {
		for _, x := range s.State.Services {
			b := "/servers/" + itoa(s.ID) + "/services/" + x.Name
			r := row{cells: []string{map[bool]string{true: "●", false: "▲"}[x.Active] + " " + x.Title, x.State, s.Name}, bad: !x.Active}
			if x.Active {
				r.acts = []action{{title: core.T("Restart", "Yeniden başlat"), do: post(c, b+"/restart", nil)}, {title: core.T("Stop…", "Durdur…"), ask: core.Tf("Everything that needs %s stops working.", "%s gerektiren her şey durur.", x.Title), do: post(c, b+"/stop", nil)}}
			} else {
				r.acts = []action{{title: core.T("Start", "Başlat"), do: post(c, b+"/start", nil)}}
			}
			rows = append(rows, r)
		}
	}
	return nil, rows, nil, nil
}

func programs(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Groups map[string][]engine.Software `json:"groups"`
	}
	if err := c.Get(ctx, "/software", &v); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, g := range []string{"php", "node", "python", "web", "database", "tools", "mail", "dns", "access", "other"} {
		for _, p := range v.Groups[g] {
			r := row{cells: []string{map[bool]string{true: "● ", false: "  "}[p.Installed] + p.Title, map[bool]string{true: "ionCube"}[p.IonCube] + p.Version, map[bool]string{true: core.T("installed", "kurulu").In(l)}[p.Installed]}, note: p.Note.In(l)}
			switch {
			case p.Removable:
				r.acts = []action{{title: core.T("Remove…", "Kaldır…"), ask: core.Tf("Take %s away?", "%s kaldırılsın mı?", p.Title), do: post(c, "/software/"+p.Name+"/remove", nil)}}
			case p.Installed:
			case p.Why.EN != "":
				r.note = p.Why.In(l)
			default:
				r.acts = []action{{title: core.T("Install", "Kur"), do: post(c, "/software/"+p.Name, nil)}}
			}
			rows = append(rows, r)
		}
	}
	return nil, rows, nil, nil
}

// helpers are the AI programs that may use the panel.
func helpers(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Programs []panel.Token `json:"programs"`
		Kinds    []struct {
			Name  string `json:"name"`
			Title string `json:"title"`
		} `json:"kinds"`
	}
	if err := c.Get(ctx, "/ai", &v); err != nil {
		return nil, nil, nil, err
	}
	var kinds []option
	for _, k := range v.Kinds {
		if k.Title == "" {
			k.Title = core.T("another one", "başka biri").In(l)
		}
		kinds = append(kinds, option{k.Name, k.Title})
	}
	news := []action{{title: core.T("Connect an AI program", "Yapay zekâ programı bağla"), fields: []field{
		{key: "program", label: core.T("Program", "Program"), options: kinds},
		{key: "may", label: core.T("What may it do?", "Ne yapabilsin?"), options: []option{{"look", core.T("only look", "yalnızca baksın").In(l)}, {"change", core.T("look and change", "baksın ve değiştirsin").In(l)}}},
		{key: "name", label: core.T("Name, if you like", "Ad, isterseniz")},
	}, do: func(ctx context.Context, v map[string]string) (api.Done, error) { return c.Post(ctx, "/ai", v) }}}
	var rows []row
	for _, t := range v.Programs {
		may := core.T("looks and changes", "bakar ve değiştirir")
		if t.ReadOnly {
			may = core.T("only looks", "yalnızca bakar")
		}
		rows = append(rows, row{cells: []string{t.Name, may.In(l), when(t.Used)}, acts: []action{{title: core.T("Remove", "Kaldır"), ask: core.T("It can no longer use the panel.", "Artık paneli kullanamaz."), do: post(c, "/account/tokens/"+itoa(t.ID)+"/remove", nil)}}})
	}
	return []string{core.T("Name", "Ad").In(l), core.T("Rights", "Yetki").In(l), core.T("Last used", "Son kullanım").In(l)}, rows, news, nil
}

func work(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var all []panel.Task
	if err := c.Get(ctx, "/tasks", &all); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	for _, t := range all {
		r := row{cells: []string{map[string]string{"running": "◐", "done": "●", "failed": "▲"}[t.State] + " " + t.Title.In(l), when(t.Created)}, bad: t.State == "failed"}
		if t.Error != nil {
			r.note = "▲ " + t.Error.In(l)
		}
		r.acts = []action{{title: core.T("Show its log", "Günlüğünü göster"), do: func(context.Context, map[string]string) (api.Done, error) { return api.Done{Task: t.ID}, nil }}}
		rows = append(rows, r)
	}
	return nil, rows, nil, nil
}

func upWord(s, l string) string {
	return map[string]core.Text{panel.Up: core.T("● online", "● yayında"), panel.Slow: core.T("◆ slow", "◆ yavaş"), panel.Wrong: core.T("▲ wrong answer", "▲ yanlış yanıt"), panel.Down: core.T("▲ down", "▲ kapalı")}[s].In(l)
}

func watchForm(s panel.Site, l string) []field {
	every := "0"
	if s.Watch != nil {
		every = strconv.Itoa(s.Watch.Every)
	}
	min := func(n string) string { return core.Tf("every %s min", "%s dakikada bir", n).In(l) }
	return []field{{key: "every", label: core.T("How often", "Ne sıklıkla"), value: every, options: []option{{"15", min("15")}, {"5", min("5")}, {"1", min("1")}, {"0", core.T("not at all", "hiç").In(l)}}},
		{key: "path", label: core.T("Page", "Sayfa"), hint: core.T("starts with /; empty leaves it as it is", "/ ile başlar; boş, olduğu gibi bırakır")},
		{key: "word", label: core.T("A word that has to be on it", "Üzerinde olması gereken sözcük"), hint: core.T("empty leaves it as it is", "boş, olduğu gibi bırakır")}}
}

func notices(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Places []panel.Place `json:"places"`
		Topics []panel.Topic `json:"topics"`
	}
	if err := c.Get(ctx, "/notices", &v); err != nil {
		return nil, nil, nil, err
	}
	all := []string{}
	for _, t := range v.Topics {
		all = append(all, t.Name)
	}
	about := core.Tf("some of: %s", "şunlardan: %s", strings.Join(all, ", "))
	var rows []row
	for _, x := range v.Places {
		at := "/notices/" + itoa(x.ID)
		if x.Kind == "mail" {
			at = "/notices/mail"
		}
		r := row{cells: []string{x.Name, x.Kind, when(x.Sent)}, note: strings.Join(x.Wants, ", ")}
		if x.Error != nil {
			r.bad, r.note = true, "▲ "+x.Error.In(l)
		}
		r.acts = []action{{title: core.T("Send a try", "Deneme gönder"), do: post(c, at+"/try", nil)},
			{title: core.T("What to write about", "Neler yazılsın"), fields: []field{{key: "wants", label: core.T("About", "Konular"), value: strings.Join(x.Wants, ", "), hint: about}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, at, map[string]any{"wants": words(v["wants"])})
			}}}
		if x.Kind != "mail" {
			r.acts = append(r.acts, action{title: core.T("Remove…", "Kaldır…"), ask: core.Tf("Send nothing to %s any more?", "%s artık ileti almasın mı?", x.Name), do: post(c, at+"/remove", nil)})
		}
		rows = append(rows, r)
	}
	add := func(kind string, f ...field) action {
		return action{title: core.Tf("Add %s", "%s ekle", map[string]string{"telegram": "Telegram", "slack": "Slack", "discord": "Discord", "address": core.T("your own address", "kendi adresinizi").In(l)}[kind]), fields: append(f, field{key: "name", label: core.T("Name (optional)", "Ad (isteğe bağlı)")}, field{key: "wants", label: core.T("About", "Konular"), value: strings.Join(all, ", ")}), do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			return c.Post(ctx, "/notices", map[string]any{"kind": kind, "name": v["name"], "token": v["token"], "chat": v["chat"], "url": v["url"], "wants": words(v["wants"])})
		}}
	}
	url := func(en, tr string) field {
		return field{key: "url", label: core.T("Address", "Adres"), hint: core.T(en, tr), secret: true}
	}
	return []string{core.T("name", "ad").In(l), core.T("kind", "tür").In(l), core.T("last", "son").In(l)}, rows, []action{
		add("telegram", field{key: "token", label: core.T("Token of the bot", "Botun anahtarı"), hint: core.T("@BotFather gives it to you after /newbot", "@BotFather, /newbot yazınca verir"), secret: true}, field{key: "chat", label: core.T("Chat ID", "Sohbet numarası"), hint: core.T("open your bot, press Start; @userinfobot tells the number", "botunuzu açıp Başlat'a basın; numarayı @userinfobot söyler")}),
		add("slack", url("Apps, Incoming Webhooks", "Uygulamalar, Incoming Webhooks")),
		add("discord", url("settings of the channel, Integrations, Webhooks", "kanalın ayarları, Entegrasyonlar, Webhook'lar")),
		add("address", url("https://…, gets JSON by POST", "https://…, JSON'u POST ile alır"))}, nil
}

func doctor(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var all []server
	if err := c.Get(ctx, "/servers", &all); err != nil {
		return nil, nil, nil, err
	}
	var rows []row
	var news []action
	for _, s := range all {
		if !s.Joined {
			continue
		}
		at := "/doctor?server=" + itoa(s.ID)
		var v struct {
			Findings []core.Finding `json:"findings"`
			Aside    []core.Finding `json:"aside"`
			Away     *core.Text     `json:"away"`
			Together int            `json:"together"`
		}
		if err := c.Get(ctx, at, &v); err != nil {
			return nil, nil, nil, err
		}
		if v.Away != nil {
			rows = append(rows, row{cells: []string{"▲", s.Name}, bad: true, note: v.Away.In(l)})
		}
		for _, f := range v.Findings {
			r := row{cells: []string{map[string]string{core.Fine: "●", core.Warn: "◆", core.Sick: "▲"}[f.State] + " " + f.Title.In(l)}, bad: f.State == core.Sick, note: f.Why.In(l)}
			if len(all) > 1 {
				r.cells = append(r.cells, s.Name)
			}
			if f.Fix != nil {
				r.acts = []action{{title: core.T("Repair", "Onar"), ask: *f.Fix, do: post(c, at, map[string]any{"ids": []string{f.ID}})}}
			}
			if strings.HasPrefix(f.ID, core.Advice) && f.State != core.Fine {
				r.acts = append(r.acts, action{title: core.T("I want it this way, put it aside", "Böyle kalsın, kenara koy"), do: post(c, "/doctor/aside?server="+itoa(s.ID), map[string]any{"id": f.ID})})
			}
			rows = append(rows, r)
		}
		for _, f := range v.Aside {
			rows = append(rows, row{cells: []string{"– " + f.Title.In(l)}, note: core.T("Put aside", "Kenara kondu").In(l), acts: []action{{title: core.T("Back to the list", "Listeye geri al"), do: post(c, "/doctor/aside?server="+itoa(s.ID), map[string]any{"id": f.ID, "back": true})}}})
		}
		if v.Together > 0 {
			news = append(news, action{title: core.Tf("Repair what is safe on %s (%d)", "%s: güvenli olanları onar (%d)", s.Name, v.Together), do: post(c, at, map[string]any{"ids": []string{}})})
		}
	}
	return nil, rows, news, nil
}

// beginnings are what the site builder can start with.
func beginnings(l string) (out []option) {
	for _, x := range builder.Starts {
		out = append(out, option{x.Name, x.Title.In(l)})
	}
	return out
}

func extensions(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	l := c.Locale
	var v struct {
		Extensions []panel.Extension `json:"extensions"`
	}
	if err := c.Get(ctx, "/extensions", &v); err != nil {
		return nil, nil, nil, err
	}
	who := []option{{"customer", core.T("Everybody", "Herkes").In(l)}, {"reseller", core.T("Resellers and administrators", "Bayiler ve yöneticiler").In(l)}, {"admin", core.T("Only administrators", "Yalnızca yöneticiler").In(l)}}
	places := []option{{"tab", core.T("In a new tab", "Yeni sekmede").In(l)}, {"page", core.T("Inside the panel", "Panelin içinde").In(l)}, {"site", core.T("Inside the panel, at every website", "Panelin içinde, her web sitesinde").In(l)}}
	var rows []row
	for _, x := range v.Extensions {
		at := "/extensions/" + itoa(x.ID)
		turn := core.T("Switch off", "Kapat")
		if x.Off {
			turn = core.T("Switch on", "Aç")
		}
		rows = append(rows, row{cells: []string{x.Name, x.Who, x.URL}, bad: x.Off, note: x.About, acts: []action{
			{title: turn, do: post(c, at, map[string]any{"off": !x.Off})},
			{title: core.T("Where it opens", "Nerede açılsın"), fields: []field{{key: "place", label: core.T("Where it opens", "Nerede açılsın"), options: places}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, at, map[string]any{"place": v["place"]})
			}},
			{title: core.T("New secret", "Yeni anahtar"), ask: core.T("The old secret stops working at once.", "Eski gizli anahtar hemen geçersiz olur."), do: post(c, at+"/secret", nil)},
			{title: core.T("Remove…", "Kaldır…"), ask: core.Tf("Take %s out of the menu?", "%s menüden kaldırılsın mı?", x.Name), do: post(c, at+"/remove", nil)},
		}})
	}
	return []string{core.T("name", "ad").In(l), core.T("for", "kimin için").In(l), core.T("address", "adres").In(l)}, rows, []action{
		{title: core.T("Add an extension", "Eklenti ekle"), fields: []field{{key: "name", label: core.T("Name", "Ad")}, {key: "url", label: core.T("Address", "Adres"), hint: core.T("starts with https://", "https:// ile başlar")}, {key: "who", label: core.T("Who sees it", "Kim görsün"), options: who}, {key: "place", label: core.T("Where it opens", "Nerede açılsın"), options: places}},
			do: func(ctx context.Context, v map[string]string) (api.Done, error) {
				return c.Post(ctx, "/extensions", map[string]any{"name": v["name"], "url": v["url"], "who": v["who"], "place": v["place"]})
			}}}, nil
}
