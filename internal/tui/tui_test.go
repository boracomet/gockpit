package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand/live"
)

var here *live.Live

func TestMain(m *testing.M) {
	var err error
	if here, err = live.Start(context.Background(), 8443); err != nil {
		panic(err)
	}
	code := m.Run()
	here.Stop()
	os.Exit(code)
}

// screen drives the model without a terminal. What a command brings comes through msgs, as in the real program.
type screen struct {
	*testing.T
	m    *model
	msgs chan tea.Msg
}

func open(t *testing.T, locale string) *screen {
	s := &screen{t, newModel(t.Context(), api.New(locale)), make(chan tea.Msg, 100)}
	s.m.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	s.run(s.m.load())
	s.run(s.m.wait())
	s.until(func() bool { return !s.m.loading })
	return s
}

func (s *screen) run(cmd tea.Cmd) {
	if cmd != nil {
		go func() { s.msgs <- cmd() }()
	}
}

// until handles messages until ok, for at most five seconds.
// to opens a section by its English name.
func (s *screen) to(title string) {
	s.Helper()
	s.run(s.m.goTo(slices.IndexFunc(sections(), func(x section) bool { return x.title.EN == title })))
	s.until(func() bool { return !s.m.loading })
}

func (s *screen) until(ok func() bool) {
	s.Helper()
	late := time.After(5 * time.Second)
	for !ok() {
		select {
		case msg := <-s.msgs:
			if all, is := msg.(tea.BatchMsg); is {
				for _, c := range all {
					s.run(c)
				}
				continue
			}
			_, next := s.m.Update(msg)
			s.run(next)
		case <-late:
			s.Fatalf("it takes too long:\n%s", s.text())
		}
	}
}

func (s *screen) press(keys ...string) {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k}
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		default:
			if len(k) == 1 {
				msg.Code = rune(k[0])
			}
		}
		_, cmd := s.m.Update(msg)
		s.run(cmd)
		s.until(func() bool { return !s.m.loading && !s.m.busy })
	}
}

func (s *screen) text() string { return ansi.Strip(s.m.draw()) }

func (s *screen) wants(all ...string) {
	s.Helper()
	got := s.text()
	for _, w := range all {
		if !strings.Contains(got, w) {
			s.Fatalf("%q is not on the screen:\n%s", w, got)
		}
	}
}

func TestSections(t *testing.T) {
	for locale, words := range map[string][]string{
		"tr": {"kahve.example", "panel-blog.example/", "7.1.4 → 7.2.0", "defne_wp", "info@kahve.example", "kahve.example", "Bağlı hesap yok", "Zamanlama", "Bu sunucu", "açık", "CyberPanel", "Nöbetçi", "defne@kahve.example", "IOPS", "whmcs-1042", "SFTP", "panel.ajans.example", "Burada yalnız", "Henüz eklenti yok", "panel.lab", "●", "Redis çalışmıyor", "PHP 8.4", "Bora iPhone", "Php.Trojan", "Yapay zekâ", "n'ye basın", "oluşturuluyor"},
		"en": {"PHP 8.3", "items", "kahve.example/forum", "MariaDB", "1 mailbox ", "Domains", "No account is linked", "Schedule", "everything", "This server", "CyberPanel", "address", "reseller", "50 MB/s", "WHMCS", "File access", "not ready", "You work alone", "No extension yet", "Servers", "Services", "Redis does not run", "installed", "open from everywhere", "Virus scan", "AI assistant", "Take over", "Work"},
	} {
		s := open(t, locale)
		for i, w := range words {
			if s.m.err != "" {
				t.Fatalf("%s page %d: %s", locale, i, s.m.err)
			}
			if w == "MariaDB" {
				w = "mariadb"
			}
			s.wants(w)
			for n, l := range strings.Split(s.text(), "\n") {
				if ansi.StringWidth(l) > 110 {
					t.Errorf("%s page %d line %d is too wide: %d", locale, i, n, ansi.StringWidth(l))
				}
			}
			if testing.Verbose() && locale == "tr" {
				t.Logf("\n%s", s.text())
			}
			if s.m.here() {
				s.press("3") // tab is the way to the other window there
			} else {
				s.press("tab")
			}
		}
	}
}

func TestFiles(t *testing.T) {
	s := open(t, "tr")
	s.press("2")
	s.wants("panel-blog.example/", "c kopyala")
	s.press("p")
	s.wants("Nereye", "kahve.example  ·  Defne Kahve")
	for i, a := range s.m.menu {
		if strings.HasPrefix(a.title.TR, "kahve.example") {
			s.m.pick = i
		}
	}
	s.press("enter")
	s.wants("wp-content/", "index.php")
	if strings.Contains(s.text(), ".htaccess") {
		t.Error("hidden files are shown")
	}
	s.press(".")
	s.wants(".htaccess")
	s.press(".")

	// The other window makes a folder and gets something of another account.
	s.press("tab", "g")
	for range len("sites") {
		s.press("backspace")
	}
	for _, r := range "sites/panel-blog.example" {
		s.press(string(r))
	}
	s.press("enter")
	s.press("n", "enter", "y", "e", "n", "i", "enter")
	s.wants("yeni/")
	to := func(name string) {
		t.Helper()
		w := s.m.win()
		w.at = slices.Index(s.m.names(s.m.duo.on), name)
		if w.at < 0 {
			t.Fatalf("%s is not there:\n%s", name, s.text())
		}
	}
	to("yeni")
	s.press("enter", "tab")
	to("index.php")
	s.press("space")
	to("logo.svg")
	s.press("space")
	s.wants("2 seçili")
	copied := func() {
		t.Helper()
		s.wants("●")
		s.until(func() bool { return s.m.log == nil || s.m.logEnd })
		s.press("esc")
		s.until(func() bool { return !s.m.loading })
	}
	s.press("c")
	copied()
	s.press("tab")
	to("logo.svg")
	to("index.php")
	s.press("tab")
	to("index.php")
	s.press("c")
	s.wants("zaten var", "İkisini de tut")
	s.press("enter")
	copied()
	s.press("tab")
	to("index (2).php")

	s.press("R")
	for range len("index (2).php") {
		s.press("backspace")
	}
	s.press("a", "enter")
	to("a")
	s.press("v")
	s.wants("<?php")
	s.press("esc", "d")
	s.wants("Çöp kutusuna taşındı")
	s.press("b")
	s.wants("Çöp kutusu", " a ")
	s.press("down", "enter")
	s.wants("Geri koy")
	s.press("enter")
	s.press("b")
	to("a")

	// The editor of this machine works on a copy.
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "sh -c 'echo x >> \"$1\"' sh")
	c := api.New("tr")
	d, err := c.Draft(t.Context(), s.m.win().user, "sites/panel-blog.example/yeni/a")
	if err != nil {
		t.Fatal(err)
	}
	e, err := d.Editor()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Run(); err != nil {
		t.Fatal(err)
	}
	s.run(s.m.written(written{d: d}))
	s.until(func() bool { return !s.m.busy && !s.m.loading })
	s.wants("Kaydedildi")
	if _, err := os.Stat(d.File()); err == nil {
		t.Error("the copy is still there")
	}
	to("a")
	s.press("v")
	if got := s.m.reading.lines; got[len(got)-2] != "x" {
		t.Errorf("the text is %q", got)
	}
	s.press("esc", "f", "l", "o", "g", "o", "enter", "enter")
	s.wants("Bulunanlar", "yeni/logo.svg")
	s.press("enter", "o")
	s.wants("logo.svg", "İzinler", "Arşiv yap")
	for n, l := range strings.Split(s.text(), "\n") {
		if ansi.StringWidth(l) > 110 {
			t.Errorf("line %d is too wide", n)
		}
	}
	s.press("esc")
	s.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.wants("wp-content/", "logo.svg")
	if testing.Verbose() {
		t.Logf("\n%s", s.text())
	}
}

func TestMakeDatabase(t *testing.T) {
	s := open(t, "tr")
	s.press("4", "n")
	s.wants("Yeni veritabanı", "MariaDB")
	s.press("d", "e", "n", "e", "m", "e", "enter", "right", "right")
	s.wants("‹ PostgreSQL ›")
	s.press("right", "right", "enter")
	s.wants("Bunları şimdi kopyalayın", "yonetici_deneme")
	s.press("enter")
	s.wants("yonetici_deneme")
	if len(here.Engine.Calls("db.create")) == 0 {
		t.Error("the engine was not asked")
	}
}

func TestMailboxesFromList(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kutular.csv")
	if err := os.WriteFile(file, []byte("liste1\nliste2,Uzun-Parola-88,200\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	do := boxesFrom(api.New("en"), "/mail/1").do
	for _, wrong := range []string{"", "/yok.csv", filepath.Dir(file)} {
		if _, err := do(t.Context(), map[string]string{"list": wrong}); err == nil {
			t.Errorf("%q was taken", wrong)
		}
	}
	if _, err := do(t.Context(), map[string]string{"list": file}); err != nil {
		t.Fatal(err)
	}
	s := open(t, "tr")
	s.press("5")
	s.wants("liste1@", "liste2@")
}

func TestQuestionBeforeDeleting(t *testing.T) {
	s := open(t, "tr")
	s.press("/", "k", "a", "h", "v", "e", "enter", "enter")
	for range len(s.m.menu) - 1 {
		s.press("down")
	}
	s.press("enter")
	s.wants("Geri gelmez", "h  hayır")
	before := len(here.Engine.Calls("site.remove"))
	s.press("h")
	if n := len(here.Engine.Calls("site.remove")); n != before {
		t.Error("it was deleted without a yes")
	}
	s.press("esc")
	s.wants("kahve.example")
}

func TestErrorPointsAtItsField(t *testing.T) {
	s := open(t, "tr")
	s.press("n", "enter", "a", "b", "enter", "enter", "enter", "enter")
	s.wants("▲")
	if s.m.focus != 0 {
		t.Errorf("the field is %d", s.m.focus)
	}
}

func TestNewContainer(t *testing.T) {
	s := open(t, "tr")
	s.press("n", "down", "enter")
	s.wants("Yeni kapsayıcı", "Kalıcı klasörler")
	for _, w := range []string{"kap.example", "NGINX"} {
		for _, r := range w {
			s.press(string(r))
		}
		s.press("enter")
	}
	s.press("enter", "enter")
	s.wants("yalnızca küçük harf")
	if s.m.focus != 1 {
		t.Errorf("the field is %d", s.m.focus)
	}
}

func TestLogOfWork(t *testing.T) {
	s := open(t, "tr")
	s.press("n", "enter")
	for _, r := range "terminal.example" {
		s.press(string(r))
	}
	s.press("enter", "enter", "enter", "enter")
	s.until(func() bool { return s.m.logEnd })
	s.wants("Bitti", "● Tamam.")
	s.press("esc", "1")
	s.wants("terminal.example")
}

func TestMakePlace(t *testing.T) {
	s := open(t, "tr")
	write := func(words string) {
		for _, r := range words {
			s.press(string(r))
		}
		s.press("enter")
	}
	s.to("Backup places")
	s.press("n", "enter")
	for _, w := range []string{"Uzak depo", "https://s3.example.com", "kova", "", "", "anahtar", "gizli-parola", "", "yedek", "", "0 4 * * *", "5"} {
		write(w)
	}
	s.wants("Uzak depo", "0 4 * * * ×5", "açık")
	s.press("down", "enter")
	s.wants("Dene", "Zamanları değiştir", "Kapat", "Çıkar…")
	s.press("down", "down", "enter")
	s.wants("kapalı")
	s.press("enter", "down", "down", "down", "enter")
	s.wants("Oradaki yedekler kalır")
	s.press("e")
	if strings.Contains(s.text(), "Uzak depo") {
		t.Errorf("the place is still there:\n%s", s.text())
	}
}

func TestSignIn(t *testing.T) {
	s := open(t, "en")
	s.to("Sign-in")
	s.wants("panel.ajans.example", "not ready", "everybody")
	s.press("n")
	s.wants("New address for a reseller", "Who needs a second step")
	s.press("enter")
	for _, r := range "tui.ajans.example" {
		s.press(string(r))
	}
	s.press("enter", "enter")
	s.wants("tui.ajans.example")
	s.press("n", "down", "enter")
	s.wants("everybody decides alone")
	s.press("right", "enter")
	s.press("n", "down", "enter")
	s.wants("‹ administrators and resellers ›")
	s.press("right", "right", "enter")
	s.press("/", "t", "u", "i", ".", "enter", "enter", "down", "enter")
	s.wants("Client ID", "Client secret")
	s.press("1", "enter", "s", "enter")
	s.wants("•", "A client ID ends in")
}

func TestAccess(t *testing.T) {
	s := open(t, "tr")
	s.to("File access")
	s.until(func() bool { return !s.m.loading })
	s.wants("SFTP", "@")
	s.press("n")
	s.wants("Yeni SSH anahtarı")
	s.press("enter", "t", "u", "i", "enter")
	for _, r := range "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEsampleSampleSampleSampleSampleSampleSample" {
		s.press(string(r))
	}
	s.press("enter")
	s.until(func() bool { return strings.Contains(s.text(), "ssh-ed25519") })
	s.wants("SSH anahtarı", "tui")
}

// The door of the panel: a device gets its settings once, and only somebody in the VPN could close the outside.
func TestVPN(t *testing.T) {
	s := open(t, "tr")
	s.to("Panel's VPN")
	s.until(func() bool { return !s.m.loading })
	s.wants("her yerden açık", "MacBook")
	s.press("n")
	s.wants("Cihaz ekle", "Dışarıyı kapat")
	s.press("enter", "t", "u", "i", "enter", "enter")
	s.wants("Bunları şimdi kopyalayın", "PrivateKey", "AllowedIPs = 10.71.12.1/32")
	s.press("enter")
	s.wants("tui")
	before := len(here.Engine.Calls("vpn.close"))
	s.press("n", "down", "down", "enter", "enter")
	s.wants("▲", "10.71.12.1")
	if len(here.Engine.Calls("vpn.close")) != before {
		t.Error("closed although nobody came through")
	}
}

func TestCloudflare(t *testing.T) {
	c := api.New("en")
	if _, err := c.Post(t.Context(), "/cloudflare", map[string]string{"token": cftest.Token}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.Post(context.Background(), "/cloudflare/remove", nil) })
	s := open(t, "en")
	s.press("7")
	s.wants("kahve.example", "flexible", "not encrypted", "straight")
	s.press("enter")
	s.wants("New record", "Attack mode on or off")
	s.press("down", "enter")
	s.wants("Encryption to this server", "Flexible")
	for range 2 {
		s.press("left")
	}
	s.wants("Full (strict)")
	s.press("enter")
	s.until(func() bool {
		return strings.Contains(s.text(), "strict") && !strings.Contains(s.text(), "not encrypted")
	})
}

func TestTeam(t *testing.T) {
	s := open(t, "en")
	s.to("Team")
	s.until(func() bool { return !s.m.loading })
	s.wants("You work alone here")
	s.press("n")
	s.wants("What may this person do?", "‹ Everything ›", "Only these websites")
	for _, r := range "can@ornek.example" {
		s.press(string(r))
	}
	s.press("enter", "enter", "right", "enter", "enter")
	for _, r := range "panel-blog.example" {
		s.press(string(r))
	}
	s.press("enter", "enter")
	s.wants("Password", "can@ornek.example")
	s.press("esc")
	s.wants("Websites and files", "panel-blog.example")
	s.press("enter", "down", "enter")
	s.wants("Command line", "E-mail")
	s.press("right", "enter")
	for range 14 {
		s.press("enter")
	}
	s.wants("can@ornek.example")
	var now struct {
		People []struct {
			What  core.Text `json:"what"`
			Where []string  `json:"websites"`
		} `json:"people"`
	}
	if err := api.New("en").Get(t.Context(), "/team", &now); err != nil || len(now.People) != 1 || now.People[0].What.EN != "Websites" || len(now.People[0].Where) != 1 {
		t.Errorf("saved as %+v %v", now, err)
	}
}

// More than the package for one account, and its mark in the list.
func TestMoreThanThePackage(t *testing.T) {
	s := open(t, "en")
	s.to("Accounts")
	s.wants("kaan@yazilim.example")
	for range 9 { // the last one, a reseller
		s.press("down")
	}
	s.press("enter")
	s.wants("Give more than the package")
	s.press("enter")
	s.wants("Added to the package")
	s.press("down") // to the disk space
	for _, r := range "5G" {
		s.press(string(r))
	}
	for range 17 {
		s.press("enter")
	}
	s.wants("Bayi +")
}

// A package without some parts of the panel.
func TestPackageWithoutParts(t *testing.T) {
	s := open(t, "en")
	s.to("Packages")
	s.wants("Başlangıç")
	s.press("n")
	s.wants("New package")
	for _, r := range "Kisa" {
		s.press(string(r))
	}
	for range len(panel.Fields) + 2 { // the name and for whom come before the limits
		s.press("down")
	}
	s.wants("Parts it does not have", "databases, mail")
	for _, r := range "mail,ftp" {
		s.press(string(r))
	}
	s.press("enter", "enter", "enter", "enter")
	s.wants("Kisa")
	for range 5 {
		s.press("down")
	}
	s.wants("without ftp, mail")
}

// The name and the colour of the whole panel.
func TestBrandForm(t *testing.T) {
	for colour, answer := range map[string]string{"red": "Write a colour as #", "7a1fa2": "Saved."} {
		s := open(t, "en")
		s.to("Sign-in")
		s.wants("panel.ajans.example")
		s.press("enter")
		s.wants("Name, colour and logo")
		s.press("down", "enter")
		s.wants("Colour of buttons and links")
		s.press("down")
		for _, r := range colour {
			s.press(string(r))
		}
		s.press("enter", "enter")
		s.wants(answer)
	}
}

func TestDomains(t *testing.T) {
	s := open(t, "tr")
	s.to("Domains")
	s.press("enter")
	s.wants("Yeni kayıt", "Şu an yanıt veren ad sunucularından aktar", "Bölge dosyasından aktar")
	s.press("enter")
	s.wants("Tür, örneğiyle", "‹ A  ")
	s.press("down", "right", "right", "right", "right", "right", "right")
	s.wants("‹ SRV  ")
	s.press("esc", "esc", "n")
	s.wants("Alan adı ekle", "Yeni alan adları neyle başlar", "İkinci ad sunucusu ekle")
}

func TestMovingActions(t *testing.T) {
	c := &api.Client{Locale: "en"}
	p := &panel.User{ID: 3, Server: 1}
	v := moving{Servers: []panel.Server{{ID: 1, Name: "bir", Joined: true}, {ID: 2, Name: "iki", Joined: true}, {ID: 4, Name: "uc"}}}
	a := v.actions(c, p, "/customers/3")
	if len(a) != 1 || len(a[0].fields) != 1 || len(a[0].fields[0].options) != 1 || a[0].fields[0].options[0].title != "iki" {
		t.Fatalf("the choice of servers is wrong: %+v", a)
	}
	v.Moves = []panel.Moving{{User: 3, State: "going"}}
	if a := v.actions(c, p, "/customers/3"); len(a) != 0 {
		t.Errorf("an account on its way can be moved: %+v", a)
	}
	v.Moves[0].State = "moved"
	if a := v.actions(c, p, "/customers/3"); len(a) != 1 || a[0].ask.EN == "" {
		t.Errorf("the old copy cannot be deleted: %+v", a)
	}
}

// The sites of an nginx that was here first: a look, what is left out, and then one of them is made.
func TestTakeover(t *testing.T) {
	s := open(t, "en")
	s.m.goTo(len(s.m.pages) - 2)
	s.run(s.m.load())
	s.until(func() bool { return !s.m.loading })
	s.wants("Press n to read")
	s.press("n")
	s.wants("Read the nginx or Apache of this server")
	s.press("enter")
	s.wants("cicek.example", "api.cicek.example", "cicek.conf:6", "one line left out")
	s.press("down", "enter", "down", "enter")
	s.wants("PHP 8.2", "/var/www/cicek")
	s.press("enter", "enter", "down", "down", "enter")
	s.wants("sub_filter")
	s.press("enter", "enter", "enter")
	s.wants("For whom", "Copy the files too")
	s.press("enter")
	s.press("enter")
	s.until(func() bool { return s.m.logEnd })
	if len(here.Engine.Calls("old.copy")) != 1 {
		t.Error("the files were not copied")
	}
}

// What an administrator read for somebody new goes to a customer: a new one, or one that is there.
func TestGiving(t *testing.T) {
	c := &api.Client{Locale: "en"}
	i := &panel.Import{Suggest: "eski", Found: &core.Found{}}
	i.Found.Parcel.Owner.Email = "eski@musteri.example"
	a := giving(c, 1, i, []panel.User{{ID: 1, Email: "me@x.example"}, {ID: 3, Email: "defne@x.example"}}, []panel.Plan{{ID: 4, Name: "Big", Role: panel.Reseller}, {ID: 5, Name: "Small", Role: panel.Customer}})
	if len(a) != 2 || a[0].fields[0].value != "eski@musteri.example" || a[0].fields[2].value != "eski" || len(a[0].fields[3].options) != 1 || a[0].fields[3].value != "5" || len(a[1].fields[0].options) != 1 || a[1].fields[0].value != "3" {
		t.Errorf("%+v", a)
	}
	if a := giving(c, 1, i, nil, nil); len(a) != 0 {
		t.Errorf("without a package and customers: %+v", a)
	}
}

// The programs that are installed: what can be done to a WordPress, and a new one.
func TestApps(t *testing.T) {
	s := open(t, "en")
	s.press("3")
	s.wants("WordPress", "kahve.example/forum", "7.1.4 → 7.2.0")
	s.press("enter")
	s.wants("Sign in", "Update", "New password", "Copy it", "Check its safety", "Remove…")
	s.press("down", "enter")
	s.wants("A backup is made first")
	s.press("esc")
	s.press("esc")
	s.press("n")
	s.wants("Install a program", "Find WordPress")
}
