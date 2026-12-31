package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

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
		{"cloudflare", "dash.cloudflare.com"},
		{"cloudflare link --token " + cftest.Token, "●"},
		{"cloudflare", "rapor.example"},
		{"cloudflare auto --orange off", "●"},
		{"cloudflare show kahve.example", "flexible"},
		{"cloudflare set kahve.example --ssl strict --attack on", "●"},
		{"cloudflare show kahve.example", "ssl strict   attack mode on"},
		{"cloudflare record kahve.example cli A 192.0.2.44 --straight", "●"},
		{"cloudflare show kahve.example", "192.0.2.44"},
		{"cloudflare orange kahve.example cli on", "●"},
		{"cloudflare remove kahve.example cli --yes", "●"},
		{"cloudflare purge kahve.example https://kahve.example/a.css", "●"},
		{"cloudflare site kahve.example --static on --browser 7 --as defne@kahve.example", "●"},
		{"cloudflare site kahve.example --as defne@kahve.example", "files on"},
		{"cloudflare site kahve.example --lead --as defne@kahve.example", "Done."},
		{"cloudflare site kahve.example --static off --as defne@kahve.example", "●"},
		{"cloudflare unlink --yes", "●"},
		{"sites add yuk.example --proxy http://203.0.113.10:3000", "Done."},
		{"sites set yuk.example --targets http://203.0.113.10:3000,http://203.0.113.11:3000 --stick on", "●"},
		{"sites show yuk.example --json", `"http://203.0.113.11:3000 1"`},
		{"sites set yuk.example --targets=", "●"},
		{"sites test kahve.example --for 30", "trycloudflare.com"},
		{"sites test kahve.example --end", "●"},
		{"cron add yeni.example @daily php artisan x", "●"},
		{"cron", "php artisan x"},
		{"accounts", "ege@ajans.example"},
		{"accounts add ali@ornek.example --role customer", "Password"},
		{"accounts pause ali@ornek.example", "●"},
		{"accounts resume ali@ornek.example", "●"},
		{"accounts remove ali@ornek.example --yes", "●"},
		{"password kaan@yazilim.example", "New password"},
		{"accounts old", "Nothing here"},
		{"import", "Nothing here"},
		{"import file cli_test.go --user kaan@yazilim.example", "satis@eski.example: needs a new password"},
		{"import database cli_test.go --user kaan@yazilim.example", "●"},
		{"import", "ready to be taken over"},
		{"import show --user kaan@yazilim.example", "PHP 8.3"},
		{"import start --user kaan@yazilim.example --site eski.example", "●"},
		{"import show --user kaan@yazilim.example", "done"},
		{"import drop --user kaan@yazilim.example", "●"},
		{"import file cli_test.go", "eski.example"},
		{"import new yeni@musteri.example --name Yeni", "yeni@musteri.example"},
		{"import show --user yeni@musteri.example", "ready to be taken over"},
		{"import drop --user yeni@musteri.example", "●"},
		{"import file cli_test.go", "eski.example"},
		{"import give kaan@yazilim.example", "●"},
		{"import show --user kaan@yazilim.example", "eski.example"},
		{"import from sftp eski.example htdocs --domain eski.example --login a --password b --user kaan@yazilim.example", "PHP 8.3"},
		{"import drop --user kaan@yazilim.example", "●"},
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
		{"vpn", "Bora iPhone"},
		{"vpn add Test phone --for iphone", "▀"},
		{"vpn add test-laptop --at vpn.panel.example", "Endpoint = vpn.panel.example:51820"},
		{"vpn --json", `"test-laptop"`},
		{"vpn remove Test phone", "●"},
		{"vpn remove test-laptop", "●"},
		{"vpn own", "tailscale0"},
		{"vpn own 203.0.113.7,198.51.100.0/24", "●"},
		{"vpn", "198.51.100.0/24"},
		{"vpn own --through tailscale0", "●"},
		{"vpn", "100.64.0.0/10"},
		{"vpn own --forget", "●"},
		{"vpn off", "●"},
		{"watch", "online"},
		{"watch yeni.example --every 5 --path /shop --slow 3", "●"},
		{"watch yeni.example", "every 5 min, page /shop"},
		{"watch now yeni.example", "The site is there"},
		{"watch kahve.example", "99."},
		{"notices", "Nöbetçi"},
		{"notices add address --url https://hook.example/x --name kanca --for site,backup", "Secret"},
		{"notices set kanca --for site", "●"},
		{"notices set mail --for backup --others on", "●"},
		{"notices secret kanca", "Secret"},
		{"notices remove kanca", "●"},
		{"doctor kahve.example", "belong to somebody else"},
		{"doctor kahve.example --repair", "The site answers"},
		{"doctor", "Redis does not run"},
		{"doctor", "(doctor aside restart)"},
		{"doctor aside restart", "Put aside"},
		{"doctor", "Put aside:"},
		{"doctor aside restart --back", "back in the list"},
		{"load", "full in about 140 days"},
		{"load --days 1", "▂"},
		{"load warn", "95 %"},
		{"load warn --cpu 80 --disk off", "Saved"},
		{"load warn", "never"},
		{"doctor --repair", "2 security updates"},
		{"doctor --only updates", "Done."},
		{"ai add My laptop --for claude", "claude mcp add"},
		{"ai add --for codex --change --as defne@kahve.example", "http_headers"},
		{"ai", "only looks"},
		{"ai --as defne@kahve.example", "Codex"},
		{"takeover here", "Left out"},
		{"takeover here --json", `"copy": "/var/www/cicek"`},
		{"takeover here --sites cicek.example --user defne@kahve.example --yes", "1840 files copied"},
		{"takeover here", "already belongs"},
		{"sites show cicek.example --json", `"to": "/yeni-sayfa"`},
		{"scan --user defne@kahve.example", "Php.Webshell"},
		{"scan run --user defne@kahve.example", "Done."},
		{"scan lock sites/kahve.example/public/x.php --user defne@kahve.example", "●"},
		{"scan remove sites/kahve.example/public/x.php --yes --user defne@kahve.example", "●"},
		{"scan nights on", "●"},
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

// Keys and FTP accounts go in and out by hand, and the private half of a key is refused.
func TestAccess(t *testing.T) {
	file := t.TempDir() + "/id.pub"
	if err := os.WriteFile(file, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEsampleSampleSampleSampleSampleSampleSample laptop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := t.TempDir() + "/id"
	if err := os.WriteFile(secret, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := func(want string, args ...string) string {
		t.Helper()
		out, err := run(t, args...)
		if err != nil {
			out += err.Error()
		}
		if !strings.Contains(out, want) {
			t.Fatalf("%v: %q, want %q", args, out, want)
		}
		return out
	}
	want("private half", "access", "key", secret)
	want("The key works now", "access", "key", file, "--name", "Terminal")
	list := want("Terminal", "access")
	number := ""
	for l := range strings.Lines(list) {
		if f := strings.Fields(l); len(f) > 2 && f[2] == "Terminal" {
			number = f[1]
		}
	}
	want("Add --yes", "access", "key", "remove", number)
	want("no longer works", "access", "key", "remove", number, "--yes")
	want("could not find", "access", "key", "remove", number, "--yes")
	want("Password: ", "access", "password")
	want("Password: ", "access", "ftp", "cizimci", "--path", "sites")
	want("-cizimci", "access")
	want("gone", "access", "ftp", "remove", "cizimci", "--yes")
	want("no FTP account", "access", "ftp", "remove", "cizimci", "--yes")
}

func TestMistakes(t *testing.T) {
	for _, line := range []string{"nothing", "sites remove kahve.example", "sites show", "sites show yok.example", "accounts pause", "sites nonsense x", "sites gate kahve.example --only QQ", "sites rule kahve.example maybe", "sites rule kahve.example remove 99", "servers nothing", "sites add bad_name", "firewall maybe", "takeover", "takeover /not/there", "takeover here --sites other.example --yes", "takeover here --as defne@kahve.example", "vpn nonsense", "vpn own 0.0.0.0/0", "vpn add", "vpn add x --for toaster", "vpn remove nobody", "vpn drop",
		"addresses add x.kahve.example --for ege@ajans.example", "addresses add neu.example", "addresses show nothing.example", "addresses remove panel.ajans.example", "addresses allow ege@ajans.example maybe", "addresses allow defne@kahve.example on --as ege@ajans.example", "google --client x --secret sample-secret", "second-step maybe", "second-step codes --as kaan@yazilim.example", "second-step drop bora@panel.example --yes", "passkeys remove 999 --yes", "brand --for ege@ajans.example",
		"cloudflare show kahve.example", "cloudflare link --token short", "cloudflare set kahve.example --ssl maybe --as defne@kahve.example", "cloudflare remove kahve.example cli", "sites test kahve.example --for 1", "sites test kahve.example --for long",
		"restore defne aaaa", "restore defne yok --yes", "backups yok", "backups places add ftp --host x", "backups places add local --path /mnt/x --as defne", "backups places add s3 --endpoint https://127.0.0.1:9000 --bucket kova --user a --password b --as defne", "backups places change yok --off", "restore yok.backup",
		"accounts move defne@kahve.example", "accounts move defne@kahve.example yok", "accounts move defne@kahve.example panel.lab", "accounts old remove defne@kahve.example --yes",
		"import show", "import start", "import file yok.tar.gz", "import from smb a.example x --domain a.example --login a --password b", "import from sftp a.example x --login a --password b"} {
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

// An AI program that comes over SSH writes one message in a line and reads one line for each question.
func TestSpeak(t *testing.T) {
	ask := func(c *cmd, lines ...string) string {
		var out strings.Builder
		if err := speak(c, strings.NewReader(strings.Join(lines, "\n")), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	c := &cmd{t.Context(), parse(nil), api.New("en")}
	got := ask(c, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_sites"}}`)
	if strings.Count(got, "\n") != 2 || !strings.Contains(got, "2025-11-25") || !strings.Contains(got, "kahve.example") {
		t.Errorf("the old words: %s", got)
	}
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	if got := ask(c, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"show_site","arguments":{"site":"kahve.example"},`+meta+`}}`); !strings.Contains(got, `"resultType":"complete"`) || strings.Contains(got, `"isError":true`) {
		t.Errorf("the new words: %s", got)
	}
	c.flags = parse([]string{"--look"})
	if got := ask(c, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+meta+`}}`); strings.Contains(got, "remove_site") || !strings.Contains(got, "show_site") {
		t.Errorf("a program that may only look gets more: %.200s", got)
	}
	if got := ask(c, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"site_do","arguments":{"site":"kahve.example","what":"restart"},`+meta+`}}`); !strings.Contains(got, `"error"`) {
		t.Errorf("a program that may only look restarts a site: %s", got)
	}
}
