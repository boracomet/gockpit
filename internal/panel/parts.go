package panel

import (
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// The parts of the panel. Somebody of a team gets some of them. Which address belongs to which part stands in one list,
// see classes in internal/web.
const (
	PartSites     = "sites"
	PartFiles     = "files"
	PartTerminal  = "terminal"
	PartGit       = "git"
	PartDatabases = "databases"
	PartMail      = "mail"
	PartDNS       = "dns"
	PartCloud     = "cloudflare"
	PartCron      = "cron"
	PartBackups   = "backups"
	PartStats     = "stats"
	PartFTP       = "ftp"
	PartSSH       = "ssh"
	PartAI        = "ai"
	PartCustomers = "customers"
	PartServer    = "server"
)

// Part is one of them, in words.
type Part struct {
	Key   string    `json:"key"`
	Title core.Text `json:"title"`
	Note  core.Text `json:"note"`
	Wide  bool      `json:"wide"` // about the whole account, so nothing for somebody who looks after single websites
}

var Parts = []Part{
	{PartSites, core.T("Websites", "Web siteleri"), core.T("Settings, domains, certificates and protection", "Ayarlar, alan adları, sertifikalar ve koruma"), false},
	{PartFiles, core.T("Files", "Dosyalar"), core.T("Look at files, change them, upload and delete", "Dosyalara bakma, değiştirme, yükleme ve silme"), false},
	{PartTerminal, core.T("Command line", "Komut satırı"), core.T("Run commands in the folder of a website", "Bir sitenin klasöründe komut çalıştırma"), false},
	{PartGit, core.T("Git", "Git"), core.T("Bring a website from a git address", "Siteyi bir git adresinden getirme"), false},
	{PartBackups, core.T("Backups", "Yedekler"), core.T("Make backups, download them and put them back", "Yedek alma, indirme ve geri yükleme"), false},
	{PartCron, core.T("Schedule", "Zamanlama"), core.T("Commands that run at fixed times", "Belirli saatlerde çalışan komutlar"), false},
	{PartStats, core.T("Visitors and logs", "Ziyaretçiler ve günlükler"), core.T("Who came, and what went wrong", "Kimler geldi, neler ters gitti"), false},
	{PartDatabases, core.T("Databases", "Veritabanları"), core.T("Make them, look into them and change them", "Oluşturma, içine bakma ve değiştirme"), false},
	{PartMail, core.T("E-mail", "E-posta"), core.T("Mailboxes and forwards", "Posta kutuları ve yönlendirmeler"), false},
	{PartDNS, core.T("Domains", "Alan adları"), core.T("The DNS records of domains", "Alan adlarının DNS kayıtları"), false},
	{PartCloud, core.Text{EN: "Cloudflare", TR: "Cloudflare"}, core.T("The linked Cloudflare account", "Bağlı Cloudflare hesabı"), true},
	{PartFTP, core.T("FTP accounts", "FTP hesapları"), core.T("Names and passwords for FTP programs", "FTP programları için ad ve parolalar"), true},
	{PartSSH, core.T("SFTP and SSH", "SFTP ve SSH"), core.T("The password and the keys of the account", "Hesabın parolası ve anahtarları"), true},
	{PartAI, core.T("AI assistant", "Yapay zekâ"), core.T("Let an AI program work here", "Bir yapay zekâ programını burada çalıştırma"), false},
	{PartCustomers, core.T("Customers", "Müşteriler"), core.T("Make, pause and delete accounts, and work in them", "Hesap açma, duraklatma, silme ve içinde çalışma"), true},
	{PartServer, core.T("Server", "Sunucu"), core.T("Servers, programs, updates and the firewall", "Sunucular, programlar, güncellemeler ve güvenlik duvarı"), true},
}

func partOf(key string) (Part, bool) {
	i := slices.IndexFunc(Parts, func(p Part) bool { return p.Key == key })
	if i < 0 {
		return Part{}, false
	}
	return Parts[i], true
}

// Features are the parts a package can leave out.
var Features = slices.DeleteFunc(slices.Clone(Parts), func(p Part) bool { return p.Key == PartSites || p.Key == PartCustomers || p.Key == PartServer })

// Offers are the parts somebody can put into a package or leave out of it. Nobody hands out what they do not have.
func (u *User) Offers() []Part {
	return slices.DeleteFunc(slices.Clone(Features), func(p Part) bool { return !u.May(p.Key) })
}

// PartNames writes parts in words.
func PartNames(keys []string, locale string) string {
	var out []string
	for _, p := range Parts { // in the order of the list
		if slices.Contains(keys, p.Key) {
			out = append(out, p.Title.In(locale))
		}
	}
	return strings.Join(out, ", ")
}

// checkOff puts the parts a package leaves out in order.
func checkOff(keys []string) ([]string, error) {
	var out []string
	for _, k := range keys {
		if !slices.ContainsFunc(Features, func(p Part) bool { return p.Key == k }) {
			return nil, core.Bad("off", core.Tf("There is no part called %s that a package can leave out.", "Paketin dışında bırakılabilecek %s adında bir bölüm yok.", k))
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out, nil
}

// partOfLimit says which part a number of a package belongs to.
var partOfLimit = map[string]string{"databases": PartDatabases, "mailboxes": PartMail, "ftp": PartFTP, "cron": PartCron, "backups": PartBackups, "targets": PartBackups}

// without takes what belongs to missing parts out of the limits.
func without(l core.Limits, off []string) core.Limits {
	for _, f := range Fields {
		if slices.Contains(off, partOfLimit[f.Key]) {
			f.Set(&l, 0)
		}
	}
	l.Shell = l.Shell && !slices.Contains(off, PartSSH)
	return l
}

// Refusal says why somebody cannot use any of these parts: it is not in the package, or the owner has not let them.
func (u *User) Refusal(parts []string) error {
	if u.Mate == nil || len(parts) > 0 && !slices.ContainsFunc(parts, func(k string) bool { return !slices.Contains(u.Off, k) }) {
		return ErrOff
	}
	return ErrPart
}

// May tells whether a part of the panel is there for somebody.
func (u *User) May(part string) bool {
	if slices.Contains(u.Off, part) {
		return false
	}
	if part == PartServer && u.Role != Admin || part == PartCustomers && u.Role == Customer {
		return false
	}
	return u.Mate == nil || u.Mate.Rights.has(part)
}
