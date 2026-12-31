package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/stand/live"
)

var here *live.Live

func TestMain(m *testing.M) {
	var err error
	if here, err = live.Start(context.Background(), 8443); err != nil {
		panic(err)
	}
	locale = "en"
	code := m.Run()
	here.Stop()
	os.Exit(code)
}

// say runs one command and returns what it writes.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	out := make(chan string)
	go func() { raw, _ := io.ReadAll(r); out <- string(raw) }()
	err = cli(t.Context(), args[0], parse(args[1:]))
	os.Stdout = old
	_ = w.Close()
	return <-out, err
}

func TestCommands(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{"help", "gockpit sites add DOMAIN"},
		{"version", "Gockpit"},
		{"status", "Debian"},
		{"sites", "kahve.example"},
		{"sites show kahve.example", "PHP 8.3"},
		{"sites --as kaan@yazilim.example", ""},
		{"sites add yeni.example --php 8.2 --web apache --ioncube", "Done."},
		{"sites show yeni.example", "apache"},
		{"sites set yeni.example --php 7.4 --memory 256 --waf on", "●"},
		{"sites show yeni.example --json", `"memory": 256`},
		{"sites restart yeni.example", "●"},
		{"sites purge yeni.example", "●"},
		{"run yeni.example php -v", "●"},
		{"backup yeni.example", "Done."},
		{"backups yeni.example", "20261231-030000"},
		{"restore yeni.example 20261231-030000 --yes", "Done."},
		{"logs yeni.example", "GET /"},
		{"sites gate yeni.example --only TR,DE", "●"},
		{"sites gate yeni.example", "Germany"},
		{"sites try yeni.example 1.0.1.1", "kept out"},
		{"sites rule yeni.example allow --from CN --path /shop", "●"},
		{"sites try yeni.example 1.0.1.1 /shop/x", "rule 1"},
		{"sites rule yeni.example ready", "xmlrpc"},
		{"sites rule yeni.example off 1", "●"},
		{"sites rule yeni.example remove 1", "●"},
		{"sites gate yeni.example --open", "●"},
		{"databases", "defne_wp"},
		{"databases add cli --site yeni.example", "Password"},
		{"databases password yonetici_cli", "Password"},
		{"databases query yonetici_cli select * from x", "Merhaba"},
		{"databases remove yonetici_cli --yes", "●"},
		{"mail", "info@kahve.example"},
		{"mail add yeni.example", "●"},
		{"mail box bora@yeni.example", "Password"},
		{"mail forward satis@yeni.example bora@yeni.example", "●"},
		{"mail records yeni.example", "MX"},
		{"dns", "kahve.example"},
		{"dns add yeni.example", "●"},
		{"dns set yeni.example test A 192.0.2.9", "●"},
		{"dns show yeni.example", "192.0.2.9"},
		{"cron add yeni.example @daily php artisan x", "●"},
		{"cron", "php artisan x"},
		{"accounts", "ege@ajans.example"},
		{"accounts add ali@ornek.example --role customer", "Password"},
		{"accounts pause ali@ornek.example", "●"},
		{"accounts resume ali@ornek.example", "●"},
		{"accounts remove ali@ornek.example --yes", "●"},
		{"password kaan@yazilim.example", "New password"},
		{"plans", "Başlangıç"},
		{"plans add Bayi-adres --role reseller --addresses on", "●"},
		{"plans --json", `"addresses": true`},
		{"addresses", "panel.ajans.example"},
		{"addresses add ofis.ajans.example --for ege@ajans.example", "ofis"},
		{"addresses show ofis.ajans.example", "A  ofis"},
		{"addresses allow ege@ajans.example on", "●"},
		{"addresses add iki.ajans.example --as ege@ajans.example", "ege@ajans.example"},
		{"addresses remove iki.ajans.example --yes", "●"},
		{"brand --for ege@ajans.example --name Ege", "●"},
		{"brand --as ege@ajans.example --logo testdata/logo.png", "●"},
		{"brand --as ege@ajans.example --no-logo", "●"},
		{"google panel.ajans.example --client 1-x.apps.googleusercontent.com --secret sample-secret --by-mail on", "●"},
		{"google panel.ajans.example", "https://panel.ajans.example:8443/login/google/back"},
		{"google panel.ajans.example --off", "●"},
		{"passkeys --as defne@kahve.example", "Nothing"},
		{"second-step staff", "●"},
		{"second-step", "administrators and resellers"},
		{"second-step off", "●"},
		{"second-step customers on --for ege@ajans.example", "●"},
		{"second-step --as ege@ajans.example", "on"},
		{"second-step customers off --as ege@ajans.example", "●"},
		{"second-step drop selin@butik.example --yes", "●"},
		{"servers", "panel.lab"},
		{"servers add iki", "join"},
		{"web", "openlitespeed"},
		{"software", "ionCube"},
		{"software install php-8.1", "Done."},
		{"firewall", "80/tcp"},
		{"firewall ban 203.0.113.9", "●"},
		{"tasks", "php-8.1"},
		{"api GET /sites", `"kahve.example"`},
		{"sites remove yeni.example --yes --files", "●"},
	} {
		got, err := run(t, strings.Fields(c.line)...)
		if err != nil {
			t.Errorf("%s: %v", c.line, err)
		} else if !strings.Contains(got, c.want) {
			t.Errorf("%s: %q is missing in\n%s", c.line, c.want, got)
		}
	}
}

func TestMistakes(t *testing.T) {
	for _, line := range []string{"nothing", "sites remove kahve.example", "sites show", "sites show yok.example", "accounts pause", "sites nonsense x", "sites gate kahve.example --only QQ", "sites rule kahve.example maybe", "sites rule kahve.example remove 99", "servers nothing", "sites add bad_name", "firewall maybe", "addresses add x.kahve.example --for ege@ajans.example", "addresses add neu.example", "addresses show nothing.example", "addresses remove panel.ajans.example", "addresses allow ege@ajans.example maybe", "addresses allow defne@kahve.example on --as ege@ajans.example", "google --client x --secret sample-secret", "second-step maybe", "second-step codes --as kaan@yazilim.example", "second-step drop bora@panel.example --yes", "passkeys remove 999 --yes", "brand --for ege@ajans.example"} {
		if got, err := run(t, strings.Fields(line)...); err == nil {
			t.Errorf("%s works: %s", line, got)
		}
	}
	if n := len(here.Engine.Calls("site.remove")); n > 1 {
		t.Errorf("a site was removed %d times", n)
	}
}

// Every command of the help is there under the name that the help shows, and has its options in words.
func TestHelpNames(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range commands {
		k := strings.Join(fixed(c.use), " ")
		if seen[k] || k == "" {
			t.Errorf("%q is there twice", c.use)
		}
		seen[k] = true
		if c.help.EN == "" || c.help.TR == "" {
			t.Errorf("%q has no explanation", c.use)
		}
	}
}
