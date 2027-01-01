package panel

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// Every program of the shop has a place on a shelf, two languages, a script the shell understands, and a way to its
// newest version that can be checked.
func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range Catalog {
		if seen[a.Name] || !regexp.MustCompile(`^[a-z0-9]+$`).MatchString(a.Name) {
			t.Errorf("%s: twice, or not a plain name", a.Name)
		}
		seen[a.Name] = true
		if !slices.ContainsFunc(AppGroups, func(g struct {
			Name  string    `json:"name"`
			Title core.Text `json:"title"`
		}) bool {
			return g.Name == a.Group
		}) {
			t.Errorf("%s stands on no shelf", a.Name)
		}
		if a.Note.EN == "" || a.Note.TR == "" || a.Note.EN == a.Note.TR || !strings.HasPrefix(a.Home, "https://") || a.from == nil {
			t.Errorf("%s: words, address or maker are missing", a.Name)
		}
		if a.Kind != core.KindPHP && a.start == "" || a.Kind == core.KindPHP && a.start != "" {
			t.Errorf("%s: how does it start?", a.Name)
		}
		own := "\n" + a.own()
		for _, f := range []string{"install", "version"} {
			if !strings.Contains(own, "\n"+f+"() {") {
				t.Errorf("%s has no %s", a.Name, f)
			}
		}
		if a.DB != "" && !a.Itself && !a.Fixed && a.Copies && !strings.Contains(own, "DBPASS") {
			t.Errorf("%s can be copied but does not learn its new database", a.Name)
		}
	}
	if len(Catalog) < 35 {
		t.Errorf("only %d programs", len(Catalog))
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell here")
	}
	for _, a := range Catalog {
		c := exec.Command(sh, "-n")
		c.Stdin = strings.NewReader(a.source())
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%s: %s", a.Name, out)
		}
	}
}

func TestVersions(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want int
	}{{"6.4.2", "6.4.10", -1}, {"6.4", "6.4.0", 0}, {"10.0", "9.9.9", 1}, {"1.2.3-beta1", "1.2.3", -1}, {"2.0.0-rc.1", "2.0.0-beta.4", 1}, {"26.11.3", "26.11.3", 0}} {
		if got := compare(x.a, x.b); got != x.want {
			t.Errorf("compare(%s, %s) = %d", x.a, x.b, got)
		}
	}
	for _, x := range []struct {
		from, to string
		want     bool
	}{{"6.4.2", "6.4.3", true}, {"6.4", "6.4.1", true}, {"6.4.2", "6.5", false}, {"5.9.9", "6.0.0", false}} {
		if small(x.from, x.to) != x.want {
			t.Errorf("small(%s, %s) is not %t", x.from, x.to, x.want)
		}
	}
}

// answers plays the makers.
func maker(pages map[string]string) asker {
	return func(_ context.Context, url string) ([]byte, error) {
		if p, ok := pages[url]; ok {
			return []byte(p), nil
		}
		return nil, errors.New("not there: " + url)
	}
}

// A new Moodle wants a new database. The shop gives an old server the newest one that still runs there.
func TestMoodleFits(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	at := "https://download.moodle.org/download.php/direct/"
	get := maker(map[string]string{
		"https://download.moodle.org/releases/latest/":    `<a href="/download.php/stable503/moodle-5.3.2.tgz.sha256">`,
		"https://download.moodle.org/releases/supported/": `<a href="/x/stable501/moodle-5.1.10.tgz.sha256"><a href="/x/stable502/moodle-5.2.6.tgz.sha256">`,
		"https://raw.githubusercontent.com/moodle/moodle/MOODLE_503_STABLE/public/admin/environment.xml": `<MOODLE version="5.1"><VENDOR name="mariadb" version="10.11.0" /><VENDOR name="postgres" version="15" /><PHP version="8.2.0"></MOODLE>
<MOODLE version="5.2"><VENDOR name="mariadb" version="10.11.0" /><VENDOR name="postgres" version="16" /><PHP version="8.3.0"></MOODLE>
<MOODLE version="5.3"><VENDOR name="mariadb" version="11.4.0" /><VENDOR name="postgres" version="17" /><PHP version="8.3.0"></MOODLE>`,
		at + "stable503/moodle-5.3.2.tgz.sha256":  "SHA256 (moodle-5.3.2.tgz) = " + sum,
		at + "stable502/moodle-5.2.6.tgz.sha256":  sum + "  moodle-5.2.6.tgz",
		at + "stable501/moodle-5.1.10.tgz.sha256": sum + "  moodle-5.1.10.tgz",
	})
	for _, x := range []struct {
		on   machine
		want string
	}{
		{machine{PHP: "8.4", DB: "mariadb", Base: "11.8.3"}, "5.3.2"}, {machine{PHP: "8.4", DB: "mariadb", Base: "10.11.19"}, "5.2.6"},
		{machine{PHP: "8.4", DB: "postgresql", Base: "15.20"}, "5.1.10"}, {machine{PHP: "8.2", DB: "mariadb", Base: "11.8.3"}, "5.1.10"}, {machine{PHP: "8.4", DB: "mariadb", Base: "10.6.12"}, ""},
	} {
		r, err := moodleRelease(t.Context(), get, "", x.on)
		if r.Version != x.want || (err == nil) != (x.want != "") || err == nil && r.check() != nil {
			t.Errorf("%+v: %+v %v", x.on, r, err)
		}
	}
}

func TestReleases(t *testing.T) {
	d := "sha256:" + strings.Repeat("ab", 32)
	list := `[{"tag_name":"v3.0.0-beta.1","assets":[{"name":"x-linux-arm64.zip","browser_download_url":"https://github.com/a/b/x3","digest":"` + d + `"}]},
{"tag_name":"v2.9.0","assets":[{"name":"x-linux-arm64.zip","browser_download_url":"https://github.com/a/b/x29"}]},
{"tag_name":"v2.8.0","assets":[{"name":"x-linux-amd64.zip","browser_download_url":"https://github.com/a/b/other","digest":"` + d + `"},{"name":"x-linux-arm64.zip","browser_download_url":"https://github.com/a/b/x28","digest":"` + d + `"}]},
{"tag_name":"v1.4.0","assets":[{"name":"x-linux-arm64.zip","browser_download_url":"https://github.com/a/b/x14","digest":"` + d + `"}]}]`
	get := maker(map[string]string{
		"https://api.github.com/repos/a/b/releases/latest":       `{"tag_name":"v2.9.0","assets":[]}`,
		"https://api.github.com/repos/a/b/releases?per_page=30":  list,
		"https://api.github.com/repos/a/b/releases?per_page=100": list,
	})
	on := machine{Arch: "arm64"}
	for _, x := range []struct {
		from             source
		want, file, have string
	}{{github("a/b", `x-linux-{arch}\.zip`), "", "https://github.com/a/b/x28", "2.8.0"}, {github("a/b", `x-linux-{arch}\.zip`, "1."), "", "https://github.com/a/b/x14", "1.4.0"}, {github("a/b", `x-linux-{arch}\.zip`), "3.0.0-beta.1", "https://github.com/a/b/x3", "3.0.0-beta.1"}} {
		r, err := x.from(t.Context(), get, x.want, on)
		if err != nil || r.File != x.file || r.Version != x.have || r.Sum != d {
			t.Errorf("%+v %v, not %s", r, err, x.file)
		}
	}
	if _, err := github("a/b", `x-linux-{arch}\.zip`)(t.Context(), get, "2.9.0", on); err == nil {
		t.Error("a file without a sum was taken")
	}
	for _, bad := range []Release{{Version: "1.0; rm -rf /", File: "https://a.example/x", Sum: d}, {Version: "1.0", File: "http://a.example/x", Sum: d}, {Version: "1.0", File: "https://a.example/x"}, {Version: "1.0", File: "https://a.example/x", Sum: "sha256:abc"}, {Version: "1.0", File: "https://a.example/$(id)", Sum: d}} {
		if bad.check() == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
}

// What a program says in its .htaccess counts below its own folder only.
func TestAppRules(t *testing.T) {
	files := cutHere + " ./.htaccess\nDeny from all\n" + cutHere + " ./config/.htaccess\nRequire all denied\n" + cutHere + " ./user/themes/.htaccess\nRedirectMatch 403 \\.yaml$\n"
	for _, m := range readMoves(files, "/blog", "mark") {
		if m.Note != "mark" || !strings.Contains(m.Match+condPaths(m), "/blog/") {
			t.Errorf("%+v reaches beyond the program", m)
		}
	}
	for _, base := range []string{"/blog", ""} {
		shut := false
		for _, m := range readMoves(files, base, "mark") {
			shut = shut || m.Code == 403 && regexp.MustCompile(m.Match).MatchString(base+"/config/secret.php") && !regexp.MustCompile(m.Match).MatchString(base+"/configuration")
		}
		if !shut {
			t.Errorf("%q: a folder that was shut with .htaccess is open: %+v", base, readMoves(files, base, "mark"))
		}
	}
}

// A folder of themes is shut but for the pictures and styles in it.
func TestAppRulesOpen(t *testing.T) {
	files := cutHere + " ./themes/.htaccess\nRequire all denied\n<Files ~ \"(?i)^.*\\.(png|css)$\">\nRequire all granted\n</Files>\n"
	for _, base := range []string{"/shop", ""} {
		m := readMoves(files, base, "mark")
		if len(m) != 1 || m[0].Code != 403 || len(m[0].If) != 1 || !m[0].If[0].Not || !regexp.MustCompile(m[0].Match).MatchString(base+"/themes/a.php") {
			t.Fatalf("%q: %+v", base, m)
		}
		for name, open := range map[string]bool{"/themes/a.CSS": true, "/themes/classic/b.png": true, "/themes/classic/secret.php": false, "/themes/theme.yml": false} {
			if regexp.MustCompile(m[0].If[0].Text).MatchString(base+name) != open {
				t.Errorf("%q: %s: %+v", base, name, m[0])
			}
		}
	}
}

func condPaths(m core.Move) (s string) {
	for _, c := range m.If {
		s += c.Text
	}
	return s
}
