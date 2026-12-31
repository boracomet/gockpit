package panel

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// How a server did over the last months, from when on somebody wants to hear about it, and what would make it safer.

// Levels say from how many percent on the administrators are told. 0 means never.
type Levels struct {
	Disk   int `json:"disk"`
	Memory int `json:"memory"` // for a quarter of an hour
	CPU    int `json:"cpu"`    // the same
}

var usualLevels = Levels{Disk: 90, Memory: 95}

func levelsKey(server int64) string { return "levels:" + itoa(server) }

func (p *Panel) Levels(ctx context.Context, server int64) Levels {
	l := usualLevels
	if json.Unmarshal([]byte(p.Setting(ctx, levelsKey(server))), &l) != nil {
		return usualLevels
	}
	return l
}

func (p *Panel) SetLevels(ctx context.Context, u *User, server int64, l Levels) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	s, err := p.Server(ctx, server)
	if err != nil {
		return err
	}
	for _, v := range []struct {
		name string
		n    int
	}{{"disk", l.Disk}, {"memory", l.Memory}, {"cpu", l.CPU}} {
		if v.n != 0 && (v.n < 10 || v.n > 99) {
			return core.Bad(v.name, core.T("Between 10 and 99 percent, or 0 for never.", "Yüzde 10 ile 99 arasında, hiçbir zaman için 0."))
		}
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, "server.levels", s.Name)
	return p.SetSetting(ctx, levelsKey(server), string(b))
}

// ServerHistory asks a server how it did over the last days.
func (p *Panel) ServerHistory(ctx context.Context, u *User, server int64, days int) (h engine.History, err error) {
	if u.Role != Admin {
		return h, core.ErrDenied
	}
	c, err := p.Engine(ctx, server)
	if err != nil {
		return h, err
	}
	return h, c.Call(ctx, "sys.history", map[string]int{"days": days}, &h, nil)
}

// lately is how much of the memory and of the processor was in use in the last quarter of an hour, in percent. Without
// a whole quarter of an hour nobody knows.
func lately(list []engine.Sample) (memory, cpu float64, ok bool) {
	if len(list) == 0 {
		return 0, 0, false
	}
	from := list[len(list)-1].At - 900
	i := slices.IndexFunc(list, func(s engine.Sample) bool { return s.At >= from })
	if part := list[i:]; part[0].At <= from+60 {
		for _, s := range part {
			memory += float64(s.Memory) * 100 / float64(max(s.MemTotal, 1))
			cpu += s.CPU
		}
		return memory / float64(len(part)), cpu / float64(len(part)), true
	}
	return 0, 0, false
}

// watchLoad tells the administrators when a server gets close to its limits.
func (p *Panel) watchLoad(ctx context.Context, s *Server, list []engine.Sample) {
	l, key, now := p.Levels(ctx, s.ID), itoa(s.ID), list[len(list)-1]
	open := core.T("See how it was before", "Öncesine bak")
	if now.DiskAll > 0 && l.Disk > 0 {
		part := int(now.Disk * 100 / now.DiskAll)
		mark := ""
		switch {
		case part >= 97: // the second and last word, also for somebody who heard the first one this week
			mark = "full97:"
		case part >= l.Disk:
			mark = "full:"
		}
		if mark != "" {
			p.warnAdmins(ctx, "disk", s.Name, Letter{Must: true, Mark: mark + key + ":" + p.week(), Subject: core.Tf("The disk of %s is nearly full", "%s sunucusunun diski dolmak üzere", s.Name), Path: "/servers/" + key + "/load", Button: open, Lines: []core.Text{
				core.Tf("%d %% are in use. A full disk stops databases and mail.", "%%%d kullanılıyor. Dolu disk veritabanlarını ve e-postayı durdurur.", part),
			}})
		}
	}
	memory, cpu, ok := lately(list)
	if ok && l.Memory > 0 && memory >= float64(l.Memory) {
		p.warnAdmins(ctx, "load", s.Name, Letter{Must: true, Mark: "memory:" + key + ":" + p.day(), Subject: core.Tf("%s has hardly any memory left", "%s sunucusunun belleği dolmak üzere", s.Name), Path: "/servers/" + key + "/load", Button: open, Lines: []core.Text{
			core.Tf("%d %% were in use for a quarter of an hour. When nothing is left, the system ends programs.", "On beş dakikadır %%%d kullanılıyor. Hiç kalmazsa sistem programları kapatır.", int(memory)),
		}})
	}
	if ok && l.CPU > 0 && cpu >= float64(l.CPU) {
		p.warnAdmins(ctx, "load", s.Name, Letter{Mark: "cpu:" + key + ":" + p.day(), Subject: core.Tf("%s has a lot to do", "%s sunucusu çok yoğun", s.Name), Path: "/servers/" + key + "/load", Button: open, Lines: []core.Text{
			core.Tf("The processor was busy at %d %% for a quarter of an hour. Websites answer slower.", "İşlemci on beş dakikadır %%%d dolu. Siteler daha yavaş yanıt verir.", int(cpu)),
		}})
	}
}

// Advice about safety that only the panel can give

func advise(id string, title, why core.Text, link, detail string) remedy {
	return remedy{Finding: core.Finding{ID: core.Advice + id, State: core.Warn, Alone: true, Title: title, Why: why, Link: link, Detail: detail}}
}

func (p *Panel) advice(ctx context.Context, server int64, sites []Site) (out []remedy) {
	old := map[string][]string{}
	for _, s := range sites {
		if s.Kind == core.KindPHP && core.PHPOld(s.PHP.Version, p.Now()) {
			old[s.PHP.Version] = append(old[s.PHP.Version], s.Title())
		}
	}
	versions := []string{}
	for v := range old {
		versions = append(versions, v)
	}
	slices.Sort(versions)
	for _, v := range versions {
		out = append(out, advise("php:"+v, core.Tf("%d sites run with PHP %s, whose makers no longer close its holes", "%d site, açıkları artık kapatılmayan PHP %s ile çalışıyor", len(old[v]), v),
			core.T("Choose a newer version in the settings of the site. If something breaks, the old one is back with one click.", "Sitenin ayarlarından daha yeni bir sürüm seçin. Bir şey bozulursa eskisine tek tıkla dönersiniz."), "/sites", strings.Join(old[v], "\n")))
	}
	if server != 1 {
		return out
	}
	people, err := store.Query(ctx, p.DB, scanUser, `SELECT `+userCols+` FROM users WHERE role = 'admin' OR boss IN (SELECT b.id FROM users b WHERE b.role = 'admin') ORDER BY email`)
	bare := []string{}
	for _, u := range people { // the team of an administrator can do nearly as much
		if u.runs() && !u.TwoFactor && !u.Suspended {
			bare = append(bare, u.Email)
		}
	}
	if err == nil && len(bare) > 0 {
		out = append(out, advise("second", core.Tf("People who look after everything here and sign in with nothing but a password: %d", "Buradaki her şeye bakan ve yalnızca parolayla giriş yapan kişi sayısı: %d", len(bare)),
			core.T("Whoever learns the password owns all servers. A passkey or a code from the phone stops them. Everybody turns it on in their own account, and here you can ask for it.", "Parolayı öğrenen bütün sunucuların sahibi olur. Bir geçiş anahtarı ya da telefondan alınan kod onu durdurur. Herkes bunu kendi hesabında açar; buradan zorunlu da yapabilirsiniz."), "/signin", strings.Join(bare, "\n")))
	}
	if p.Setting(ctx, "hostname:1") == "" {
		out = append(out, advise("name", core.T("The panel has no name of its own", "Panelin kendine ait bir adı yok"),
			core.T("So browsers warn about its certificate, and people get used to clicking warnings away. Many mail servers also refuse its letters. Give the server a name such as panel.example.com.", "Bu yüzden tarayıcılar sertifikası için uyarır ve insanlar uyarıları geçmeye alışır. Birçok posta sunucusu da mektuplarını reddeder. Sunucuya panel.ornek.com gibi bir ad verin."), "/servers/1", ""))
	}
	if p.Far(ctx) == nil {
		out = append(out, advise("far", core.T("Backups only lie on the same server", "Yedekler yalnızca aynı sunucuda duruyor"),
			core.T("When its disk breaks or somebody gets in, the backups are gone too. Send a copy to another place.", "Disk bozulursa ya da biri içeri girerse yedekler de gider. Bir kopyayı başka bir yere gönderin."), "/settings", ""))
	}
	return out
}

func asideKey(server int64) string { return "aside:" + itoa(server) }

func (p *Panel) aside(ctx context.Context, server int64) (ids []string) {
	_ = json.Unmarshal([]byte(p.Setting(ctx, asideKey(server))), &ids)
	return ids
}

// SetAside puts advice away that somebody does not want to follow, or brings it back.
func (p *Panel) SetAside(ctx context.Context, u *User, server int64, id string, away bool) error {
	if u.Role != Admin {
		return core.ErrDenied
	}
	s, err := p.Server(ctx, server)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(id, core.Advice) || len(id) > 100 {
		return core.Bad("id", core.T("Only advice can be put aside. What is broken stays in the list.", "Yalnızca öneriler kenara konabilir. Bozuk olan listede kalır."))
	}
	ids := slices.DeleteFunc(p.aside(ctx, server), func(x string) bool { return x == id })
	what := "doctor.mind"
	if away {
		ids, what = append(ids, id), "doctor.aside"
	}
	if len(ids) > 200 {
		return core.ErrDenied
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	p.Audit(ctx, u, what, strings.TrimSpace(s.Name+" "+strings.TrimPrefix(id, core.Advice)))
	return p.SetSetting(ctx, asideKey(server), string(b))
}

// placed leads the links of the engine, which does not know its own number, to the right server.
func placed(f *core.Finding, server int64) {
	switch f.Link {
	case "/security":
		f.Link += "?server=" + itoa(server)
	case "/servers":
		f.Link += "/" + itoa(server)
	}
}
