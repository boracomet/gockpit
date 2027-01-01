package web

import (
	"github.com/boracomet/gockpit/internal/brand"
	"slices"
	"strconv"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// People who know another panel find the same groups in the same order here. Every tile leads to a page of this panel;
// drawings, words and colours are our own.

// at is the address of a part of a site. Somebody with several sites chooses one first.
func at(sites []panel.Site, part string) string {
	if len(sites) == 1 {
		return "/sites/" + strconv.FormatInt(sites[0].ID, 10) + "/" + part
	}
	return "/sites?for=" + part
}

func cpanelGroups(v *view) []group {
	s, u := v.Sites, v.In
	i := func(en, tr, icon, path string) item { return item{Title: core.T(en, tr), Icon: icon, Path: path} }
	out := []group{
		{core.T("Email", "E-posta"), []item{i("Email Accounts", "E-posta Hesapları", "mail", "/mail"), i("Forwarders", "Yönlendiriciler", "right", "/mail"), i("Autoresponders", "Otomatik Yanıtlayıcılar", "refresh", "/mail"), i("Default Address", "Varsayılan Adres", "at", "/mail"), i("Email Deliverability", "E-posta Teslim Edilebilirliği", "check", "/mail"), i("Connect Devices", "Cihaz Bağlama", "link", "/mail"), i("Mailing Lists", "Posta Listeleri", "people", "/mail"), i("Spam Filters", "Spam Süzgeçleri", "shield", "/mail"), i("Track Delivery", "Teslimat Takibi", "search", "/mail"), i("Calendars and Contacts", "Takvimler ve Kişiler", "clock", "/mail")}},
		{core.T("Files", "Dosyalar"), []item{i("File Manager", "Dosya Yöneticisi", "folder", "/files"), i("Directory Privacy", "Dizin Gizliliği", "lock", at(s, "security")), i("Disk Usage", "Disk Kullanımı", "chart", "/account/usage"), i("FTP Accounts", "FTP Hesapları", "up", "/access#by-ftp"), i("Backup", "Yedekleme", "archive", at(s, "backups")), i("Git Version Control", "Git Sürüm Denetimi", "branch", at(s, "deploy"))}},
		{core.T("Databases", "Veritabanları"), []item{i("Manage My Databases", "Veritabanlarımı Yönet", "database", "/databases"), i("Database Wizard", "Veritabanı Sihirbazı", "plus", "/databases"), i("Run SQL", "SQL Çalıştır", "terminal", "/databases"), i("PostgreSQL Databases", "PostgreSQL Veritabanları", "database", "/databases")}},
		{core.T("Domains", "Alan Adları"), []item{i("Domains", "Alan Adları", "globe", "/sites"), i("Site Publisher", "Site Oluşturucu", "edit", at(s, "build")), i("Create a New Domain", "Yeni Alan Adı Oluştur", "plus", "/sites/new"), i("Take Over Sites", "Siteleri Aktar", "down", "/takeover"), i("Aliases", "Takma Adlar", "copy", at(s, "domains")), i("Redirects", "Yönlendirmeler", "right", at(s, "domains")), i("Zone Editor", "Bölge Düzenleyicisi", "signpost", "/dns"), i("Cloudflare", "Cloudflare", "link", "/cloudflare")}},
		{core.T("Metrics", "Ölçümler"), []item{i("Visitors", "Ziyaretçiler", "person", at(s, "stats")), i("Errors", "Hatalar", "alert", at(s, "logs")), i("Bandwidth", "Bant Genişliği", "chart", at(s, "stats")), i("Raw Access", "Ham Erişim", "text", at(s, "logs")), i("Resource Usage", "Kaynak Kullanımı", "activity", "/account/usage"), i("Site Monitoring", "Site İzleme", "check", at(s, "watch"))}},
		{core.T("Security", "Güvenlik"), []item{i("SSH Access", "SSH Erişimi", "terminal", "/access#by-ssh"), i("IP Blocker", "IP Engelleyici", "x", at(s, "security")), i("SSL/TLS", "SSL/TLS", "lock", at(s, "ssl")), i("SSL/TLS Status", "SSL/TLS Durumu", "check", at(s, "ssl")), i("ModSecurity", "ModSecurity", "shield", at(s, "security")), i("Virus Scanner", "Virüs Tarayıcısı", "search", "/scan"), i("Two-Factor Authentication", "İki Faktörlü Kimlik Doğrulama", "key", "/account"), i("Passkeys", "Geçiş Anahtarları", "lock", "/account"), i("Manage API Tokens", "API Anahtarlarını Yönet", "code", "/account")}},
		{core.T("Software", "Yazılım"), []item{i(brand.Name+" Apps", brand.Name+" Apps", "box", "/apps"), i("My Programs", "Programlarım", "grid", "/apps/mine"), i("Select PHP Version", "PHP Sürümü Seç", "code", at(s, "settings")), i("PHP INI Editor", "PHP INI Düzenleyicisi", "sliders", at(s, "settings")), i("Setup Node.js App", "Node.js Uygulaması Kur", "box", "/sites/new"), i("Setup Python App", "Python Uygulaması Kur", "box", "/sites/new"), i("Optimize Website", "Siteyi Hızlandır", "bolt", at(s, "speed"))}},
		{core.T("Advanced", "Gelişmiş"), []item{i("Cron Jobs", "Cron İşleri", "clock", "/cron"), i("Run a Command", "Komut Çalıştır", "terminal", at(s, "terminal")), i("AI Assistant", "Yapay Zekâ", "spark", "/ai"), i("Activity", "Etkinlik", "activity", "/activity"), i("Running Work", "Süren İşler", "refresh", "/tasks")}},
		{core.T("Preferences", "Tercihler"), []item{i("Password & Security", "Parola ve Güvenlik", "key", "/account"), i("Contact Information", "İletişim Bilgileri", "bell", "/notices"), i("Change Language", "Dili Değiştir", "globe", "/account"), i("Change Style", "Stili Değiştir", "sliders", "/account"), i("User Manager", "Kullanıcı Yöneticisi", "people", "/team"), i("Team Manager", "Ekip Yöneticisi", "people", "/team")}},
	}
	if u.Limits.Shell {
		for g := range out {
			if out[g].Title.EN == "Advanced" {
				out[g].Items = slices.Insert(out[g].Items, 1, i("Terminal", "Terminal", "terminal", "/terminal"))
			}
		}
	}
	if u.Role != panel.Customer {
		g := group{core.T("Account Functions", "Hesap İşlevleri"), []item{i("List Accounts", "Hesapları Listele", "people", "/customers"), i("Create a New Account", "Yeni Hesap Oluştur", "plus", "/customers"), i("Packages", "Paketler", "box", "/plans"), i("Orders", "Siparişler", "cart", "/orders"), i("Edit Zone Templates", "Bölge Şablonlarını Düzenle", "copy", "/dns/template"), i("Sign-in and Logo", "Giriş ve Logo", "lock", "/signin")}}
		if u.Role == panel.Admin {
			g.Items = append(g.Items, i("Server Information", "Sunucu Bilgisi", "server", "/servers/1"), i("Cluster", "Sunucu Kümesi", "server", "/servers"), i("DNS Cluster", "DNS Kümesi", "signpost", "/dns/second"), i("Service Manager", "Servis Yöneticisi", "gear", "/servers/1"), i("Diagnose and Repair", "Tanı ve Onarım", "heal", "/doctor"), i("PHP and other programs", "PHP ve diğer programlar", "grid", "/software"), i("Host Access Control", "Sunucu Erişim Denetimi", "shield", "/security"), i("Panel behind a VPN", "Paneli VPN Arkasına Al", "lock", "/vpn"), i("Basic Setup", "Temel Kurulum", "sliders", "/settings"))
		}
		out = append([]group{g}, out...)
	}
	return fits(u, out)
}

func pleskMenu(v *view) []group {
	i := func(en, tr, icon, path string) item {
		return item{Title: core.T(en, tr), Icon: icon, Path: path, Here: v.Path == path || path != "/" && len(v.Path) > len(path) && v.Path[:len(path)+1] == path+"/"}
	}
	home := i("Websites & Domains", "Web Siteleri ve Alan Adları", "globe", "/")
	home.Here = home.Here || len(v.Path) >= 6 && v.Path[:6] == "/sites"
	mine := group{Items: []item{home, i("Mail", "Posta", "mail", "/mail"), i("Applications", "Uygulamalar", "box", "/apps"), i("Files", "Dosyalar", "folder", "/files"), i("Databases", "Veritabanları", "database", "/databases"), i("DNS", "DNS", "signpost", "/dns"), i("Cloudflare", "Cloudflare", "link", "/cloudflare"), i("Scheduled Tasks", "Zamanlanmış Görevler", "clock", "/cron"), i("FTP & SSH Access", "FTP ve SSH Erişimi", "key", "/access"), i("Statistics", "İstatistikler", "chart", "/account/usage"), i("Notifications", "Bildirimler", "bell", "/notices"), i("Virus Scan", "Virüs Taraması", "shield", "/scan"), i("AI Assistant", "Yapay Zekâ", "spark", "/ai"), i("Users", "Kullanıcılar", "people", "/team"), i("Account", "Hesap", "person", "/account")}}
	if v.U.Limits.Shell {
		at := slices.IndexFunc(mine.Items, func(x item) bool { return x.Path == "/access" })
		mine.Items = slices.Insert(mine.Items, at+1, i("SSH Terminal", "SSH Terminali", "terminal", "/terminal"))
	}
	out := []group{mine}
	if v.In.Role != panel.Customer {
		out = append([]group{{core.T("Hosting Services", "Barındırma Hizmetleri"), []item{i("Customers", "Müşteriler", "people", "/customers"), i("Service Plans", "Hizmet Planları", "box", "/plans"), i("Orders", "Siparişler", "cart", "/orders"), i("Sign-in & Branding", "Giriş ve Marka", "lock", "/signin")}}}, out...)
	}
	if v.In.Role == panel.Admin {
		out = append(out, group{core.T("Server Management", "Sunucu Yönetimi"), []item{i("Servers", "Sunucular", "server", "/servers"), i("Tools & Settings", "Araçlar ve Ayarlar", "sliders", "/settings"), i("Updates & Components", "Güncellemeler ve Bileşenler", "grid", "/software"), i("Firewall", "Güvenlik Duvarı", "shield", "/security"), i("Panel behind a VPN", "Paneli VPN Arkasına Al", "lock", "/vpn"), i("Diagnose & Repair", "Tanı ve Onarım", "heal", "/doctor")}})
	}
	return fits(v.In, out)
}
