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
		{"backups yeni.example", "one site"},
		{"restore yeni.example latest --yes", "Done."},
		{"restore yeni.example latest --yes --settings", "Done."},
		{"backup defne", "Done."},
		{"backups", "defne@kahve.example"},
		{"backups defne", "everything"},
		{"backups files defne aaaa", "info@kahve.example"},
		{"restore defne aaaa --yes --mailbox info@kahve.example --dns kahve.example", "Done."},
		{"restore defne aaaa --yes", "Done."},
		{"backups remove defne bbbb --yes", "●"},
		{"backups when", "0 3 * * *"},
		{"backups when 0 4 * * 1 --keep 5", "●"},
		{"backups when --user defne", "0 4 * * 1"},
		{"backups when 0 5 * * * --keep 3 --user defne", "●"},
		{"backups when --user defne --standard", "●"},
		{"backups places add s3 --endpoint https://s3.example.com --bucket yedek --user a --password b --name Uzak", "●"},
		{"backups places", "Uzak"},
		{"backups places test Uzak", "●"},
		{"backups places change Uzak --when never --keep 4 --share ege@ajans.example", "●"},
		{"backups places", "never ×4"},
		{"backups places change Uzak --when 0_5_*_*_* --share none --off", "●"},
		{"backups places", "off"},
		{"backups places --as defne", "This server"},
		{"backups places add sftp --host depo.example.com --user a --password b --name Benim --as defne", "●"},
		{"backups places --as defne", "Benim"},
		{"backups places remove Benim --yes --as defne", "●"},
		{"backups places remove Uzak --yes", "●"},
		{"backups password", "Password"},
		{"backup panel", "Done."},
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
		got, err := run(t, words(c.line)...)
		if err != nil {
			t.Errorf("%s: %v", c.line, err)
		} else if !strings.Contains(got, c.want) {
			t.Errorf("%s: %q is missing in\n%s", c.line, c.want, got)
		}
	}
}

// words cuts a line at its spaces. A _ stands for a space inside a word.
func words(line string) []string {
	all := strings.Fields(line)
	for i := range all {
		if strings.HasPrefix(all[i], "0_") {
			all[i] = strings.ReplaceAll(all[i], "_", " ")
		}
	}
	return all
}

func TestMistakes(t *testing.T) {
	for _, line := range []string{"nothing", "sites remove kahve.example", "sites show", "sites show yok.example", "accounts pause", "sites nonsense x", "sites gate kahve.example --only QQ", "sites rule kahve.example maybe", "sites rule kahve.example remove 99", "servers nothing", "sites add bad_name", "firewall maybe", "restore defne aaaa", "restore defne yok --yes", "backups yok", "backups places add ftp --host x", "backups places add local --path /mnt/x --as defne", "backups places add s3 --endpoint https://127.0.0.1:9000 --bucket kova --user a --password b --as defne", "backups places change yok --off", "restore yok.backup"} {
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
