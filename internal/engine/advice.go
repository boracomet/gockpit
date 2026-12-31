package engine

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Advice about safety. Nothing here is broken; it could be harder to break in. What somebody wants to keep as it is can be
// put aside in the panel.

func (e *Engine) adviceAils(ctx context.Context) (out []ail) {
	for _, f := range []func(context.Context) []ail{rootAils, openAils, e.nightAils, restartAils, releaseAils} {
		out = append(out, f(ctx)...)
	}
	if len(out) == 0 {
		out = append(out, well(core.Advice+"none", core.T("The settings of the server are safe", "Sunucunun ayarları güvenli")))
	}
	return out
}

func advise(id string, title, why core.Text) ail {
	a := ill(core.Advice+id, core.Warn, title, why)
	a.Alone = true // it changes how the server behaves, so somebody has to want it
	return a
}

const rootConf = "/etc/ssh/sshd_config.d/00-" + brand.Bin + "-root.conf" // the first word about a setting counts

// sshSays asks SSH itself what it would do for the user root.
func sshSays(ctx context.Context) map[string]string {
	if sshdReady() != nil {
		return nil
	}
	s, err := output(ctx, "sshd", "-T", "-C", "user=root,host=example.com,addr=203.0.113.1")
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for l := range strings.Lines(s) {
		k, v, _ := strings.Cut(strings.TrimSpace(l), " ")
		out[strings.ToLower(k)] = v
	}
	return out
}

// rootByPassword tells whether somebody who guesses the password of root is in.
func rootByPassword(says map[string]string, status string) bool {
	if f := strings.Fields(status); len(f) > 1 && f[1] != "P" { // locked, or there is none
		return false
	}
	return says["permitrootlogin"] == "yes" && (says["passwordauthentication"] == "yes" || says["kbdinteractiveauthentication"] == "yes")
}

func rootAils(ctx context.Context) []ail {
	says := sshSays(ctx)
	status, err := output(ctx, "passwd", "-S", "root")
	if says == nil || err != nil || !rootByPassword(says, status) {
		return nil
	}
	a := advise("root", core.T("root can sign in over SSH with a password", "root, SSH'ye parolayla girebiliyor"), core.T("Programs all over the world try passwords for root all day. A key cannot be guessed.", "Dünyanın her yerindeki programlar gün boyu root için parola dener. Anahtar tahmin edilemez."))
	if !rootHasKey(says["authorizedkeysfile"]) {
		a.Why = core.T(a.Why.EN+" Give root an SSH key first (ssh-copy-id on your computer). Then a button here switches the password off.", a.Why.TR+" Önce root'a bir SSH anahtarı verin (bilgisayarınızda ssh-copy-id). Sonra buradaki düğme parolayı kapatır.")
		return []ail{a}
	}
	a.repair(core.T("Lets root in with a key only. root has one already; make sure that you hold it. Signed-in people stay.", "root yalnızca anahtarla girebilir. root'un anahtarı var; sizde olduğundan emin olun. Açık oturumlar sürer."), func(ctx context.Context, _ func(string)) error {
		if _, err := write(rootConf, "# Written by the doctor of the panel. Delete this file to let root in with a password again.\nPermitRootLogin prohibit-password\n", 0o644); err != nil {
			return err
		}
		if err := run(ctx, "sshd", "-t"); err != nil {
			_ = drop(rootConf)
			return err
		}
		if rootByPassword(sshSays(ctx), "") {
			_ = drop(rootConf)
			return core.Conflict(core.T("Another line in /etc/ssh/sshd_config says something else and comes first. Change PermitRootLogin there.", "/etc/ssh/sshd_config içindeki başka bir satır daha önce geliyor ve farklı söylüyor. PermitRootLogin ayarını orada değiştirin."))
		}
		_ = systemctl(ctx, "reload", "ssh.service") // where a socket starts it, the next visitor meets the new settings anyway
		return nil
	})
	return []ail{a}
}

func rootHasKey(files string) bool {
	for f := range strings.FieldsSeq(files) {
		f = strings.NewReplacer("%h", "/root", "%u", "root", "%%", "%").Replace(f)
		if !strings.HasPrefix(f, "/") {
			f = "/root/" + f
		}
		b, _ := os.ReadFile(f)
		for l := range strings.Lines(string(b)) {
			// A line that only says "log in as somebody else", as clouds write it, opens nothing.
			if l = strings.TrimSpace(l); l != "" && l[0] != '#' && !strings.Contains(l, "command=") && (strings.Contains(l, "ssh-") || strings.Contains(l, "ecdsa-") || strings.Contains(l, "sk-")) {
				return true
			}
		}
	}
	return false
}

// inside are programs that nobody on the internet has to reach.
var inside = map[int]string{3306: "MariaDB, MySQL", 5432: "PostgreSQL", 6379: "Redis", 11211: "Memcached", 27017: "MongoDB", 9200: "Elasticsearch", 5984: "CouchDB", 2375: "Docker", 5000: "Docker Registry"}

func openAils(ctx context.Context) (out []ail) {
	f, err := savedWall()
	if err != nil || !has("nft") {
		return nil
	}
	s, _ := output(ctx, "ss", "-Hltnp")
	ports := exposed(f, readPorts(s))
	const link = "/security"
	if !f.On {
		a := advise("wall", core.T("The firewall is off", "Güvenlik duvarı kapalı"), core.T("Every program of this server that listens can be reached from everywhere. Switched on, only the doors you need stay open; SSH and the panel always do.", "Bu sunucuda dinleyen her programa her yerden ulaşılır. Açıkken yalnızca gereken kapılar açık kalır; SSH ve panel her zaman açıktır."))
		a.Link = link
		out = append(out, a)
	}
	if !f.Guard {
		a := advise("guard", core.T("Nobody locks out people who guess passwords", "Parola deneyenleri kimse engellemiyor"), core.T("With it, an address that fails again and again is shut out for a while.", "Açıkken, art arda yanlış deneyen adres bir süre engellenir."))
		a.Link = link
		out = append(out, a)
	}
	for _, l := range ports {
		a := advise(fmt.Sprintf("port:%d", l.port), core.Tf("Everybody can reach port %d (%s)", "%d portuna (%s) herkes ulaşabiliyor", l.port, inside[l.port]), core.T("Websites on this server reach it without that. Close the port in the firewall, or let only certain addresses in.", "Bu sunucudaki siteler buna gerek duymadan ulaşır. Portu güvenlik duvarında kapatın ya da yalnızca belli adreslere açın."))
		a.Link, a.Detail = link, l.name
		if l.name == "docker-proxy" {
			a.Why = core.T("Docker opens its ports past the firewall. Start the container with 127.0.0.1 in front of the port, such as -p 127.0.0.1:"+fmt.Sprint(l.port)+":"+fmt.Sprint(l.port)+".", "Docker, portlarını güvenlik duvarının önünden açar. Kapsayıcıyı portun önüne 127.0.0.1 yazarak başlatın, örneğin -p 127.0.0.1:"+fmt.Sprint(l.port)+":"+fmt.Sprint(l.port)+".")
			a.Link = ""
		}
		out = append(out, a)
	}
	return out
}

// exposed are the programs for the inside that the outside can reach.
func exposed(f core.Firewall, list []listens) (out []listens) {
	for _, l := range list {
		if inside[l.port] == "" || slices.ContainsFunc(out, func(x listens) bool { return x.port == l.port }) {
			continue
		}
		open := !f.On || l.name == "docker-proxy" || slices.ContainsFunc(f.Open, func(p core.Port) bool {
			return p.Proto == "tcp" && (p.Number == l.port || p.To > 0 && p.Number <= l.port && l.port <= p.To)
		})
		if open {
			out = append(out, l)
		}
	}
	return out
}

// nightly tells whether security updates install themselves, whoever switched that on. Ubuntu brings it along.
func nightly(ctx context.Context) bool {
	s, _ := output(ctx, "apt-config", "dump", "APT::Periodic::Unattended-Upgrade")
	_, v, _ := strings.Cut(s, `"`)
	v, _, _ = strings.Cut(v, `"`)
	return v != "" && v != "0" && exists("/usr/bin/unattended-upgrade")
}

func (e *Engine) nightAils(ctx context.Context) []ail {
	if nightly(ctx) {
		return nil
	}
	a := advise("nights", core.T("Security updates wait for somebody to install them", "Güvenlik güncellemeleri birinin kurmasını bekliyor"), core.T("Known holes are used within days. At night the server can close them by itself.", "Bilinen açıklar günler içinde kullanılır. Sunucu bunları gece kendisi kapatabilir."))
	a.repair(core.T("Installs security updates every night from now on. Nothing else is updated.", "Bundan sonra her gece güvenlik güncellemelerini kurar. Başka bir şey güncellenmez."), func(ctx context.Context, log func(string)) error {
		return e.autoUpdates(ctx, true, log)
	})
	return []ail{a}
}

func restartAils(context.Context) []ail {
	if !exists("/run/reboot-required") {
		return nil
	}
	a := advise("restart", core.T("The server waits for a restart", "Sunucu yeniden başlatılmayı bekliyor"), core.T("An update is installed, but the old version still runs until then. It takes a minute or two.", "Bir güncelleme kuruldu ama o zamana kadar eski sürüm çalışıyor. Bir iki dakika sürer."))
	b, _ := os.ReadFile("/run/reboot-required.pkgs")
	names := strings.Fields(string(b))
	slices.Sort(names)
	a.Detail, a.Link = short(strings.Join(slices.Compact(names), "\n")), "/servers"
	return []ail{a}
}

// releaseAils tells when the makers of the system stop closing holes. Both systems keep a list of these days themselves.
func releaseAils(context.Context) []ail {
	is := osRelease()
	b, _ := os.ReadFile("/usr/share/distro-info/" + filepath.Base(is["ID"]) + ".csv")
	end := releaseEnds(string(b), is["VERSION_CODENAME"])
	if end.IsZero() || time.Until(end) > 120*86400*time.Second {
		return nil
	}
	day := end.Format("2006-01-02")
	a := advise("release", core.Tf("%s gets security updates only until %s", "%s yalnızca %s tarihine kadar güvenlik güncellemesi alıyor", is["PRETTY_NAME"], day), core.T("After that nobody closes holes in it any more. Set up a new server with a newer system and move the accounts, or update the system.", "Ondan sonra açıklarını kimse kapatmaz. Daha yeni bir sistemle yeni sunucu kurup hesapları taşıyın ya da sistemi yükseltin."))
	if time.Now().After(end) {
		a.Title = core.Tf("%s gets no security updates since %s", "%s, %s tarihinden beri güvenlik güncellemesi almıyor", is["PRETTY_NAME"], day)
	}
	return []ail{a}
}

func releaseEnds(list, series string) time.Time {
	r := csv.NewReader(strings.NewReader(list))
	r.FieldsPerRecord = -1 // a version without an end yet has a shorter line
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 || series == "" {
		return time.Time{}
	}
	at := func(name string) int { return slices.Index(rows[0], name) }
	for _, r := range rows[1:] {
		if i := at("series"); i < 0 || i >= len(r) || r[i] != series {
			continue
		}
		for _, col := range []string{"eol-lts", "eol-server", "eol"} { // who runs a server gets them the longest
			if i := at(col); i >= 0 && i < len(r) {
				if t, err := time.Parse("2006-01-02", r[i]); err == nil {
					return t
				}
			}
		}
	}
	return time.Time{}
}
