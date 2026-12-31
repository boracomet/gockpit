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
		"tr": {"kahve.example", "defne_wp", "info@kahve.example", "kahve.example", "Bağlı hesap yok", "Zamanlama", "Nöbetçi", "defne@kahve.example", "IOPS", "SFTP", "panel.ajans.example", "panel.lab", "●", "Redis çalışmıyor", "PHP 8.4", "Bora iPhone", "Php.Trojan", "Yapay zekâ", "n'ye basın", "oluşturuluyor"},
		"en": {"PHP 8.3", "MariaDB", "mailboxes", "Domains", "No account is linked", "Schedule", "address", "reseller", "50 MB/s", "File access", "not ready", "Servers", "Services", "Redis does not run", "installed", "open from everywhere", "Virus scan", "AI assistant", "Take over", "Work"},
	} {
		s := open(t, locale)
		for i, w := range words {
			if s.m.err != "" {
				t.Fatalf("%s page %d: %s", locale, i, s.m.err)
			}
			if i > 0 && w == "MariaDB" {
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
			s.press("tab")
		}
	}
}

func TestMakeDatabase(t *testing.T) {
	s := open(t, "tr")
	s.press("2", "n")
	s.wants("Yeni veritabanı", "MariaDB")
	s.press("d", "e", "n", "e", "m", "e", "enter", "right")
	s.wants("‹ PostgreSQL ›")
	s.press("right", "enter")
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
	s.press("3")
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
	s.press("n", "a", "b", "enter", "enter", "enter", "enter")
	s.wants("▲")
	if s.m.focus != 0 {
		t.Errorf("the field is %d", s.m.focus)
	}
}

func TestLogOfWork(t *testing.T) {
	s := open(t, "tr")
	s.press("n")
	for _, r := range "terminal.example" {
		s.press(string(r))
	}
	s.press("enter", "enter", "enter", "enter")
	s.until(func() bool { return s.m.logEnd })
	s.wants("Bitti", "● Tamam.")
	s.press("esc", "1")
	s.wants("terminal.example")
}

func TestSignIn(t *testing.T) {
	s := open(t, "en")
	for range slices.IndexFunc(sections(), func(x section) bool { return x.title.EN == "Sign-in" }) {
		s.press("tab")
	}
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
	s.run(s.m.goTo(slices.IndexFunc(sections(), func(x section) bool { return x.title.EN == "File access" })))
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
	s.run(s.m.goTo(slices.IndexFunc(sections(), func(x section) bool { return x.title.EN == "Panel's VPN" })))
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
	s.press("5")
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
