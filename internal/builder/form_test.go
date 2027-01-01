package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func formed(t *testing.T) *Site {
	t.Helper()
	s := &Site{Name: `O'Neil \ "Co" ?><?php evil(); /*`, Lang: "tr", Pages: []Page{{Title: "Ana"}, {Slug: "yaz", Title: "Bize \\' yazın", Parts: []Part{{Kind: "text"},
		{Kind: "form", Title: "Yazın", To: " info@ornek.example ", Button: "Yolla", Items: []Item{{Title: `Tel'); evil();//`}, {}}}}}}}
	if err := s.Fix(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestForm(t *testing.T) {
	s := formed(t)
	names, all, err := s.Files("ornek.example", "public/web")
	if err != nil || len(names) != 4 || !Made(all[Sender]) {
		t.Fatalf("%v %v", names, err)
	}
	page, code := all["yaz.html"], all[Sender]
	for _, w := range []string{`action="send.php"`, `value="yaz-2"`, `id="sent-2"`, "Yolla", "Mesajınız", `name="ask1"`} {
		if !strings.Contains(page, w) {
			t.Errorf("%s is not on the page", w)
		}
	}
	for _, w := range []string{`'/../../.messages'`, `'noreply@ornek.example'`, `'yaz-2' => array('n' => 2, 'back' => 'yaz.html'`, `'to' => 'info@ornek.example'`, `O\'Neil \\ "Co"`, `Tel\'); evil();//`} {
		if !strings.Contains(code, w) {
			t.Errorf("%s is not in the program", w)
		}
	}
	if strings.Contains(page, "info@ornek.example") {
		t.Error("robots can read who gets the messages")
	}
	s.Written = []string{"send.php", "../send.php", "a.html"}
	if err := s.Fix(); err != nil || len(s.Written) != 2 {
		t.Errorf("%v %v", s.Written, err)
	}
	for _, to := range []string{"x", "a@b", "a@b.c\nBcc: d@e.f", "a b@c.de", "a@b.de,c@d.de"} {
		p := Part{Kind: "form", To: to}
		if p.fix(nil) == nil {
			t.Errorf("%q passes as an address", to)
		}
	}
	p := Part{Kind: "text", To: "a@b.de"}
	if err := p.fix(nil); err != nil || p.To != "" {
		t.Error("an address where no form is")
	}
}

// The program is tried for real where PHP is there; scripts/lab/builder.sh does it on a server in any case.
func TestSender(t *testing.T) {
	bin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("no PHP here")
	}
	_, all, err := formed(t).Files("ornek.example", "public")
	if err != nil {
		t.Fatal(err)
	}
	top := t.TempDir()
	pub := filepath.Join(top, "public")
	if err := os.Mkdir(pub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pub, Sender), []byte(all[Sender]), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "-l", filepath.Join(pub, Sender)).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	send := func(post string) {
		t.Helper()
		run := `$_SERVER["REQUEST_METHOD"]="POST";$_SERVER["HTTP_HOST"]="ornek.example";$_SERVER["REMOTE_ADDR"]="192.0.2.1";` + post + `;require $argv[1];`
		if out, err := exec.Command(bin, "-d", "sendmail_path=/usr/bin/true", "-r", run, filepath.Join(pub, Sender)).CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatalf("%v %s", err, out)
		}
	}
	count := func() int { l, _ := filepath.Glob(filepath.Join(top, Messages, "*.json")); return len(l) }
	const good = `$_POST=["form"=>"yaz-2","name"=>"Ayşe","email"=>"ayse@ornek.example","message"=>"Merhaba\nsize","ask1"=>"555"]`
	send(good)
	l, _ := filepath.Glob(filepath.Join(top, Messages, "*.json"))
	if len(l) != 1 {
		t.Fatalf("%d messages", len(l))
	}
	raw, err := os.ReadFile(l[0])
	m, ok := ReadMessage(filepath.Base(l[0]), string(raw))
	if err != nil || !ok || m.Name != "Ayşe" || m.Text != "Merhaba\nsize" || !m.Mailed || len(m.More) != 1 || m.More[0].Text != "555" {
		t.Errorf("%v %+v", err, m)
	}
	for _, bad := range []string{`;$_POST["website"]="x"`, `;$_POST["email"]="a@b.de\nBcc: x@y.de"`, `;$_POST["name"]="a\nb"`, `;$_POST["name"]=["a"]`, `;$_POST["form"]="other"`, `;$_POST["message"]="\xff"`, `;$_SERVER["HTTP_ORIGIN"]="https://evil.example"`} {
		if send(good + bad); count() != 1 {
			t.Fatalf("%s is a message", bad)
		}
	}
	for range 7 {
		send(good + `;$_SERVER["HTTP_ORIGIN"]="https://ornek.example"`)
	}
	if n := count(); n != 5 {
		t.Errorf("one visitor wrote %d messages in an hour", n)
	}
}
