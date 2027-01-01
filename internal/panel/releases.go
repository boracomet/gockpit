package panel

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// Release is one version of a program: where its file lies, and the sum its maker publishes for it. npm, pip and WP-CLI
// check what they fetch themselves, so their programs have only a version.
type Release struct {
	Version string `json:"version"`
	File    string `json:"file,omitempty"`
	Sum     string `json:"sum,omitempty"` // sha256:…, sha512:…, md5:…, sha256:address of a file with it, or gpg:address of the signature
	PHP     string `json:"php,omitempty"` // only for this version of PHP
}

// ask gets a page of a maker. Tests answer themselves.
type asker func(ctx context.Context, url string) ([]byte, error)

// source finds a release: the newest one, or the one called want.
type source func(ctx context.Context, get asker, want string, on machine) (Release, error)

// machine is what a release has to run on.
type machine struct {
	Arch, PHP string
	DB, Base  string // mariadb and its version
}

var (
	makers     = &http.Client{Timeout: 40 * time.Second}
	reSum      = regexp.MustCompile(`^(sha256:[0-9a-f]{64}|sha512:[0-9a-f]{128}|md5:[0-9a-f]{32}|(?:gpg|sha256):https://\S+)$`)
	reVersion  = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]{0,40}$`)
	reTrial    = regexp.MustCompile(`(?i)(alpha|beta|rc|dev|preview|nightly|[-.]a[0-9]|[-.]b[0-9])`)
	reAddress  = regexp.MustCompile(`^https://[A-Za-z0-9.-]+/[A-Za-z0-9._~/%+@=?&-]+$`)
	errRelease = &core.Error{Status: 502, Code: "maker", Msg: core.T("The maker of this program does not answer, or shows no version that can be checked. Try again later.", "Bu programın yapımcısı yanıt vermiyor ya da doğrulanabilir bir sürüm göstermiyor. Daha sonra yeniden deneyin.")}
)

// noRelease is what people read when err kept a release from being found.
func noRelease(err error) error {
	if e := (*core.Error)(nil); errors.As(err, &e) && e.Code == "busy" {
		return e
	}
	return errRelease.With(err)
}

func askMaker(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "hosting-panel")
	core.AskAs(req)
	res, err := makers.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if err := core.TooOften(res, time.Now()); err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", url, res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 16<<20))
}

func askJSON(ctx context.Context, get asker, url string, out any) error {
	raw, err := get(ctx, url)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// github reads the releases of a project. file is a regular expression for the name of the file; {v} stands for the
// version, {arch} for the processor and {php} for the version of PHP. GitHub keeps a sum of every file from the moment its maker put it there.
func github(repo, file string, line ...string) source { // line: only versions that begin with it
	type release struct {
		Tag    string `json:"tag_name"`
		Draft  bool   `json:"draft"`
		Pre    bool   `json:"prerelease"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	return func(ctx context.Context, get asker, want string, on machine) (r Release, err error) {
		at := "https://api.github.com/repos/" + repo + "/releases"
		var all []release
		if want == "" && line == nil {
			var one release
			if err := askJSON(ctx, get, at+"/latest", &one); err != nil {
				return r, err
			}
			all = append(all, one)
		}
		look := func() (Release, bool) {
			for _, x := range all {
				v := tagVersion(x.Tag)
				if x.Draft || want == "" && (x.Pre || reTrial.MatchString(x.Tag)) || want != "" && v != want || line != nil && !strings.HasPrefix(v, line[0]) {
					continue
				}
				arch := map[string]string{"amd64": "(?:amd64|x86_64|x64|64bit)", "arm64": "(?:arm64|aarch64)"}[on.Arch]
				re, err := regexp.Compile("^" + strings.NewReplacer("{v}", regexp.QuoteMeta(v), "{arch}", cmp.Or(arch, "none"), "{php}", regexp.QuoteMeta(on.PHP)).Replace(file) + "$")
				if err != nil {
					return r, false
				}
				for _, a := range x.Assets {
					if re.MatchString(a.Name) && a.Digest != "" {
						return Release{Version: v, File: a.URL, Sum: a.Digest}, true
					}
				}
			}
			return r, false
		}
		if r, ok := look(); ok {
			return r, nil
		}
		if err := askJSON(ctx, get, at+"?per_page="+map[bool]string{true: "30", false: "100"}[line == nil], &all); err != nil {
			return r, err
		}
		if r, ok := look(); ok {
			return r, nil
		}
		return r, errors.New("no release of " + repo + " with a sum")
	}
}

// tagVersion takes away what stands before the number: v1.2, release-2026-07-14, mybb_1841.
func tagVersion(tag string) string {
	i := strings.IndexFunc(tag, func(r rune) bool { return r >= '0' && r <= '9' })
	if i < 0 {
		return ""
	}
	return strings.TrimSuffix(tag[i:], "-stable")
}

// npm asks the registry. Node checks the sum of every package itself.
func npm(name string) source {
	return func(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
		var v struct {
			Version string `json:"version"`
			Dist    struct {
				Integrity string `json:"integrity"`
			} `json:"dist"`
		}
		if err := askJSON(ctx, get, "https://registry.npmjs.org/"+name+"/"+cmp.Or(want, "latest"), &v); err != nil {
			return r, err
		}
		if v.Dist.Integrity == "" {
			return r, errors.New(name + " has no sum")
		}
		return Release{Version: v.Version}, nil
	}
}

// pypi asks the index of Python. pip checks the sum of every package itself.
func pypi(name string) source {
	return func(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
		at := "https://pypi.org/pypi/" + name + "/json"
		if want != "" {
			at = "https://pypi.org/pypi/" + name + "/" + want + "/json"
		}
		var v struct {
			Info struct {
				Version string `json:"version"`
			} `json:"info"`
		}
		err = askJSON(ctx, get, at, &v)
		return Release{Version: v.Info.Version}, err
	}
}

// packagist asks for the versions of a PHP project. Composer fetches it at the commit the maker named.
func packagist(name string) source {
	return func(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
		var v struct {
			Packages map[string][]struct {
				Version string `json:"version"`
			} `json:"packages"`
		}
		if err := askJSON(ctx, get, "https://repo.packagist.org/p2/"+name+".json", &v); err != nil {
			return r, err
		}
		for _, x := range v.Packages[name] {
			n := strings.TrimPrefix(x.Version, "v")
			if want == "" && !reTrial.MatchString(n) || want != "" && n == want {
				return Release{Version: n}, nil
			}
		}
		return r, errors.New("no version of " + name)
	}
}

func wordpressRelease(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
	if want != "" {
		return Release{Version: want}, nil
	}
	var v struct {
		Offers []struct {
			Version string `json:"version"`
		} `json:"offers"`
	}
	if err := askJSON(ctx, get, "https://api.wordpress.org/core/version-check/1.7/", &v); err != nil {
		return r, err
	}
	if len(v.Offers) == 0 {
		return r, errors.New("no version of WordPress")
	}
	return Release{Version: v.Offers[0].Version}, nil
}

// plugin asks the directory of WordPress for the version of a plugin.
func wordpressPlugin(name string) source {
	return func(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
		var v struct {
			Version string `json:"version"`
		}
		if want == "" {
			err = askJSON(ctx, get, "https://api.wordpress.org/plugins/info/1.0/"+name+".json", &v)
			want = v.Version
		}
		return Release{Version: want}, err
	}
}

func prestashopRelease(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
	type release struct {
		Version string `json:"version"`
		Kind    string `json:"distribution"`
		Zip     string `json:"zip_download_url"`
		MD5     string `json:"zip_md5"`
		State   string `json:"stability"`
	}
	if want == "" {
		var v release
		err := askJSON(ctx, get, "https://api.prestashop-project.org/prestashop/stable", &v)
		return Release{Version: v.Version, File: v.Zip, Sum: "md5:" + v.MD5}, err
	}
	var all []release
	if err := askJSON(ctx, get, "https://api.prestashop-project.org/prestashop", &all); err != nil {
		return r, err
	}
	for _, v := range all {
		if v.Version == want && v.MD5 != "" {
			return Release{Version: v.Version, File: v.Zip, Sum: "md5:" + v.MD5}, nil
		}
	}
	return r, errors.New("no such version of PrestaShop")
}

func typo3Release(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
	type release struct {
		Version string `json:"version"`
		Tar     struct {
			Sum string `json:"sha256sum"`
		} `json:"tar_package"`
	}
	var v release
	if want != "" {
		err = askJSON(ctx, get, "https://get.typo3.org/api/v1/release/"+want, &v)
	} else {
		var majors []struct {
			Version float64 `json:"version"`
			Title   string  `json:"title"`
		}
		if err := askJSON(ctx, get, "https://get.typo3.org/api/v1/major/", &majors); err != nil {
			return r, err
		}
		for _, m := range majors { // the newest one that is looked after for long
			if strings.Contains(m.Title, "LTS") {
				err = askJSON(ctx, get, "https://get.typo3.org/api/v1/major/"+strconv.Itoa(int(m.Version))+"/release/latest", &v)
				break
			}
		}
	}
	return Release{Version: v.Version, File: "https://get.typo3.org/" + v.Version + "/tar.gz", Sum: "sha256:" + v.Tar.Sum}, err
}

// firstWord is the sum in a file that says "sum  name".
func firstWord(raw []byte) string {
	f := strings.Fields(string(raw))
	if len(f) == 0 {
		return ""
	}
	return strings.ToLower(f[0])
}

func phpbbRelease(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
	if want == "" {
		var v struct {
			Stable map[string]struct {
				Current string `json:"current"`
			} `json:"stable"`
		}
		if err := askJSON(ctx, get, "https://version.phpbb.com/phpbb/versions.json", &v); err != nil {
			return r, err
		}
		for _, x := range v.Stable {
			if want == "" || newer(x.Current, want) {
				want = x.Current
			}
		}
	}
	f := strings.Split(want+".", ".")
	at := "https://download.phpbb.com/pub/release/" + f[0] + "." + f[1] + "/" + want + "/phpBB-" + want + ".tar.bz2"
	return Release{Version: want, File: at, Sum: "sha256:" + at + ".sha256"}, nil // their server only lets the script read it
}

var (
	reMoodle     = regexp.MustCompile(`/stable([0-9]+)/moodle-([0-9]+\.[0-9]+(?:\.[0-9]+)?)\.tgz\.sha256`)
	reMoodleNeed = regexp.MustCompile(`(?s)<MOODLE version="([0-9.]+)".*?</MOODLE>`)
	reMoodlePHP  = regexp.MustCompile(`<PHP version="([0-9.]+)"`)
	reMoodleBase = regexp.MustCompile(`<VENDOR name="(mariadb|postgres)" version="([0-9.]+)"`)
)

// moodleRelease finds the newest Moodle that gets along with the PHP and the database of this server: a new Moodle
// often wants a newer database than the system brings.
func moodleRelease(ctx context.Context, get asker, want string, on machine) (r Release, err error) {
	branch := ""
	if want == "" {
		type line struct{ branch, version string }
		var all []line
		for _, page := range []string{"latest", "supported"} {
			raw, err := get(ctx, "https://download.moodle.org/releases/"+page+"/")
			if err != nil {
				return r, err
			}
			for _, m := range reMoodle.FindAllSubmatch(raw, -1) {
				all = append(all, line{string(m[1]), string(m[2])})
			}
		}
		if len(all) == 0 {
			return r, errors.New("no version of Moodle")
		}
		slices.SortStableFunc(all, func(a, b line) int { return compare(b.version, a.version) })
		needs, err := get(ctx, "https://raw.githubusercontent.com/moodle/moodle/MOODLE_"+all[0].branch+"_STABLE/public/admin/environment.xml")
		if err != nil {
			return r, err
		}
		fits := map[string]bool{}
		for _, m := range reMoodleNeed.FindAllSubmatch(needs, -1) {
			php := reMoodlePHP.FindSubmatch(m[0])
			ok := php != nil && (on.PHP == "" || compare(on.PHP, string(php[1])) >= 0)
			for _, v := range reMoodleBase.FindAllSubmatch(m[0], -1) {
				if on.Base != "" && strings.HasPrefix(on.DB, string(v[1])) && compare(on.Base, string(v[2])) < 0 {
					ok = false
				}
			}
			fits[string(m[1])] = ok
		}
		for _, x := range all {
			if f := strings.Split(x.version, "."); fits[f[0]+"."+f[1]] {
				branch, want = x.branch, x.version
				break
			}
		}
		if want == "" {
			return r, core.Bad("app", core.T("The database of this server is too old for every Moodle that still gets updates.", "Bu sunucunun veritabanı, hâlâ güncelleme alan bütün Moodle sürümleri için çok eski."))
		}
	} else {
		f := strings.Split(want+".0", ".")
		if branch = f[0] + "0" + f[1]; len(f[1]) > 1 {
			branch = f[0] + f[1]
		}
	}
	at := "https://download.moodle.org/download.php/direct/stable" + branch + "/moodle-" + want + ".tgz"
	raw, err := get(ctx, at+".sha256")
	// "SHA256 (moodle-5.3.2.tgz) = sum" or "sum  moodle-5.3.2.tgz"
	sum := ""
	for _, f := range strings.Fields(string(raw)) {
		if len(f) == 64 {
			sum = f
		}
	}
	return Release{Version: want, File: at, Sum: "sha256:" + sum}, err
}

func nextcloudRelease(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
	name := "latest.tar.bz2"
	if want != "" {
		name = "nextcloud-" + want + ".tar.bz2"
	}
	at := "https://download.nextcloud.com/server/releases/"
	raw, err := get(ctx, at+name+".sha256")
	if err != nil {
		return r, err
	}
	if want == "" {
		// The file behind "latest" does not say its version, so the list of releases does.
		if g, err := github("nextcloud-releases/server", `nextcloud-{v}\.tar\.bz2`)(ctx, get, "", machine{}); err == nil {
			return g, nil
		}
		return r, errors.New("no version of Nextcloud")
	}
	for l := range strings.Lines(string(raw)) {
		if strings.HasSuffix(strings.TrimSpace(l), name) {
			return Release{Version: want, File: at + name, Sum: "sha256:" + firstWord([]byte(l))}, nil
		}
	}
	return r, errors.New("no sum for Nextcloud")
}

func phpmyadminRelease(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
	if want == "" {
		var v struct {
			Version string `json:"version"`
		}
		if err := askJSON(ctx, get, "https://www.phpmyadmin.net/home_page/version.json", &v); err != nil {
			return r, err
		}
		want = v.Version
	}
	at := "https://files.phpmyadmin.net/phpMyAdmin/" + want + "/phpMyAdmin-" + want + "-all-languages.tar.gz"
	sum, err := get(ctx, at+".sha256")
	return Release{Version: want, File: at, Sum: "sha256:" + firstWord(sum)}, err
}

var reWikis = regexp.MustCompile(`href="([0-9]+\.[0-9]+)/"`)
var reWiki = regexp.MustCompile(`href="mediawiki-([0-9]+\.[0-9]+\.[0-9]+)\.tar\.gz\.sig"`)

// mediawikiRelease finds the newest version. Its makers sign their files and publish no sums.
func mediawikiRelease(ctx context.Context, get asker, want string, _ machine) (r Release, err error) {
	const at = "https://releases.wikimedia.org/mediawiki/"
	branch := ""
	if want == "" {
		page, err := get(ctx, at)
		if err != nil {
			return r, err
		}
		var all []string
		for _, m := range reWikis.FindAllSubmatch(page, -1) {
			all = append(all, string(m[1]))
		}
		slices.SortFunc(all, func(a, b string) int { return compare(b, a) })
		for _, b := range all[:min(len(all), 3)] { // the newest folder may hold only trial versions
			if page, err = get(ctx, at+b+"/"); err != nil {
				return r, err
			}
			for _, m := range reWiki.FindAllSubmatch(page, -1) {
				if v := string(m[1]); want == "" || newer(v, want) {
					want, branch = v, b
				}
			}
			if want != "" {
				break
			}
		}
		if want == "" {
			return r, errors.New("no version of MediaWiki")
		}
	} else {
		f := strings.Split(want+".", ".")
		branch = f[0] + "." + f[1]
	}
	file := at + branch + "/mediawiki-" + want + ".tar.gz"
	return Release{Version: want, File: file, Sum: "gpg:" + file + ".sig"}, nil
}

// Comparing versions

func parts(v string) (out []int) {
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r < '0' || r > '9' }) {
		n, _ := strconv.Atoi(f)
		out = append(out, n)
	}
	return out
}

// compare puts versions in order: 1.10 comes after 1.9, and a trial version before the finished one.
func compare(a, b string) int {
	a, _, _ = strings.Cut(a, "+")
	b, _, _ = strings.Cut(b, "+")
	numbers := func(a, b string) int {
		x, y := parts(a), parts(b)
		for len(x) < len(y) {
			x = append(x, 0)
		}
		for len(y) < len(x) {
			y = append(y, 0)
		}
		return slices.Compare(x, y)
	}
	if c := numbers(a, b); c != 0 && !reTrial.MatchString(a+b) {
		return c
	}
	a, trialA, _ := strings.Cut(a, "-")
	b, trialB, _ := strings.Cut(b, "-")
	if c := numbers(a, b); c != 0 {
		return c
	}
	switch {
	case trialA == trialB:
		return 0
	case trialA == "":
		return 1
	case trialB == "":
		return -1
	}
	return strings.Compare(trialA, trialB)
}

func newer(a, b string) bool { return compare(a, b) > 0 }

// small tells whether the way from one version to the next only repairs things: 6.4.1 → 6.4.3, but not 6.4 → 6.5.
func small(from, to string) bool {
	a, b := parts(from), parts(to)
	return len(a) > 0 && len(b) > 0 && a[0] == b[0] && (len(a) < 2 && len(b) < 2 || len(a) > 1 && len(b) > 1 && a[1] == b[1])
}

func (r *Release) check() error {
	if !reVersion.MatchString(r.Version) || r.File != "" && (!reAddress.MatchString(r.File) || !reSum.MatchString(r.Sum)) {
		return errRelease.With(fmt.Errorf("release %+v", *r))
	}
	return nil
}

const releaseFresh = 6 * 3600

// Release is the newest version of a program. The answer is kept for some hours, because makers do not like to be asked
// all the time, and it still counts for a week when a maker does not answer.
func (p *Panel) release(ctx context.Context, a *App, want string, on machine) (r Release, err error) {
	if a.from == nil {
		return Release{}, errRelease
	}
	key := a.key(on)
	if want != "" {
		if !reVersion.MatchString(want) {
			return r, core.Bad("release", core.T("Write a version such as 6.4.2.", "6.4.2 gibi bir sürüm yazın."))
		}
		if r, err = a.from(ctx, p.Makers, want, on); err != nil {
			return r, noRelease(err)
		}
		return r, r.check()
	}
	var raw string
	var at int64
	have := p.DB.QueryRowContext(ctx, `SELECT data, at FROM releases WHERE app = ?`, key).Scan(&raw, &at) == nil && json.Unmarshal([]byte(raw), &r) == nil
	if have && p.now()-at < releaseFresh {
		return r, nil
	}
	now, err := a.from(ctx, p.Makers, "", on)
	if err == nil {
		err = now.check()
	}
	if err != nil {
		if have && p.now()-at < 7*86400 {
			slog.Warn("the maker of a program does not answer", "app", a.Name, "err", err)
			return r, nil
		}
		var own *core.Error
		if errors.As(err, &own) {
			return r, err
		}
		return r, noRelease(err)
	}
	b, err := json.Marshal(now)
	if err != nil {
		return r, err
	}
	_, err = p.DB.ExecContext(ctx, `INSERT INTO releases (app, data, at) VALUES (?1, ?2, ?3) ON CONFLICT (app) DO UPDATE SET data = ?2, at = ?3`, key, string(b), p.now())
	return now, err
}

// known releases, without asking anybody.
func (p *Panel) knownReleases(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := p.DB.QueryContext(ctx, `SELECT app, data FROM releases`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var key, raw string
		var r Release
		if rows.Scan(&key, &raw) == nil && json.Unmarshal([]byte(raw), &r) == nil {
			name, _, _ := strings.Cut(key, "/")
			if out[name] == "" || newer(r.Version, out[name]) {
				out[name] = r.Version
			}
		}
	}
	return out
}

// AskRelease finds the release of a program without a panel around it. scripts/lab/releases looks with it whether every
// program of the shop still has one that can be checked.
func AskRelease(ctx context.Context, get asker, name, arch, php string) (key string, r Release, err error) {
	a, ok := AppByName(name)
	if !ok {
		return "", r, core.ErrNotFound
	}
	on := machine{Arch: arch, PHP: cmp.Or(a.To, php)}
	if r, err = a.from(ctx, get, "", on); err == nil {
		err = r.check()
	}
	return a.key(on), r, err
}

// key is the name under which a release is kept.
func (a *App) key(on machine) string {
	key := a.Name
	if a.arch {
		key += "/" + on.Arch
	}
	if a.perPHP {
		key += "/" + on.PHP
	}
	if a.perBase {
		f := strings.Split(on.Base+".", ".")
		key += "/" + on.DB + " " + f[0] + "." + f[1]
	}
	return key
}
