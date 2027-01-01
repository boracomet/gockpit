package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadMoney(t *testing.T) {
	for s, want := range map[string]int64{"90 ₺": 9000, "€ 3,50": 350, "$3.5": 350, "1.234,50 TL": 123450, "1,234.50 $": 123450, "1 234,50 €": 123450, "1.500 ₺": 150000, "0.99": 99, "12": 1200} {
		if m, ok := readMoney(s); !ok || m.cents != want {
			t.Errorf("%q is %d %v", s, m.cents, ok)
		}
	}
	for _, s := range []string{"", "gratis", "3.50.1 €", "3-4 €", "12.34.56", "99999999999 €", "1,2345", "5 € / 6 €"} {
		if m, ok := readMoney(s); ok {
			t.Errorf("%q is %+v", s, m)
		}
	}
}

func TestShop(t *testing.T) {
	for _, x := range [][]Item{{{Title: "a", Price: "viel"}}, {{Price: "3 €"}}, {{Title: "a", Price: "3 €"}, {Title: "b", Price: "3 $"}}} {
		p := Part{Kind: "shop", Items: x}
		if p.fix(nil) == nil {
			t.Errorf("%+v passes", x)
		}
	}
	for _, x := range [][2]string{{"viel", ""}, {"3 $", ""}, {"3 €", "50 $"}, {"", "50 €"}, {"0 €", "50 €"}} {
		p := Part{Kind: "shop", Items: []Item{{Title: "a", Price: "3 €"}}, Carry: x[0], Free: x[1]}
		if p.fix(nil) == nil {
			t.Errorf("delivery for %q, nothing from %q passes", x[0], x[1])
		}
	}
	s := &Site{Name: "Fırın", Lang: "tr", Pages: []Page{{Title: "Sipariş", Parts: []Part{{Kind: "shop", To: "info@ornek.example", Carry: "49,90 ₺", Free: "1.500 ₺", Items: []Item{{Title: "Ekmek's", Price: "12,50 ₺"}, {Title: "Pasta", Price: "1.200 ₺"}, {Title: "Çay", Price: "30 ₺"}}}}}}}
	if err := s.Fix(); err != nil || !s.HasForm() {
		t.Fatal(err)
	}
	_, all, err := s.Files("ornek.example", "public")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{`name="count3"`, `name="phone"`, "Siparişi gönder", "1.200 ₺", "Kargo: 49,90 ₺ · 1.500 ₺ ve üzeri siparişte kargo ücretsiz"} {
		if !strings.Contains(all["index.html"], w) {
			t.Errorf("%s is not on the page", w)
		}
	}
	bin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("no PHP here")
	}
	top := t.TempDir()
	pub := filepath.Join(top, "public")
	if err := os.Mkdir(pub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pub, Sender), []byte(all[Sender]), 0o600); err != nil {
		t.Fatal(err)
	}
	order := func(more string) int {
		t.Helper()
		run := `$_SERVER["REQUEST_METHOD"]="POST";$_SERVER["HTTP_HOST"]="ornek.example";$_SERVER["REMOTE_ADDR"]="192.0.2.1";$_POST=["form"=>"index-1","name"=>"Ada","email"=>"ada@ornek.example","phone"=>"555","message"=>"","count1"=>"3","count2"=>"1","count3"=>"0","price1"=>"1","total"=>"1"];` + more + `require $argv[1];`
		if out, err := exec.Command(bin, "-d", "sendmail_path=/usr/bin/true", "-r", run, filepath.Join(pub, Sender)).CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatalf("%v %s", err, out)
		}
		l, _ := filepath.Glob(filepath.Join(top, Messages, "*.json"))
		return len(l)
	}
	for _, bad := range []string{`$_POST["count1"]=$_POST["count2"]="0";`, `$_POST["count1"]="-3";`, `$_POST["count1"]="1.5";`, `$_POST["count1"]="1000";`, `$_POST["count1"]=["1"];$_POST["count2"]="";`, `$_POST["phone"]="";`, `$_POST["name"]="";`} {
		if n := order(bad); n != 0 {
			t.Fatalf("%s is an order", bad)
		}
	}
	if n := order(""); n != 1 {
		t.Fatalf("%d orders", n)
	}
	l, _ := filepath.Glob(filepath.Join(top, Messages, "*.json"))
	raw, err := os.ReadFile(l[0])
	m, ok := ReadMessage(filepath.Base(l[0]), string(raw))
	if err != nil || !ok || m.Total != "1.287,40 ₺" || len(m.More) != 5 || m.More[0] != (Answer{"3 × Ekmek's", "37,50 ₺"}) || m.More[1].Text != "1.200,00 ₺" || m.More[2] != (Answer{"Kargo", "49,90 ₺"}) || m.More[4].Text != "555" || !m.Mailed {
		t.Errorf("%v %+v", err, m)
	}
	if err := os.Remove(l[0]); err != nil {
		t.Fatal(err)
	}
	order(`$_POST["count3"]="9";`) // 1.507,50 ₺
	l, _ = filepath.Glob(filepath.Join(top, Messages, "*.json"))
	if raw, err = os.ReadFile(l[0]); err != nil {
		t.Fatal(err)
	}
	if m, _ = ReadMessage(filepath.Base(l[0]), string(raw)); m.Total != "1.507,50 ₺" || m.More[3] != (Answer{"Kargo", "0,00 ₺"}) {
		t.Errorf("a large order: %+v", m)
	}
}
