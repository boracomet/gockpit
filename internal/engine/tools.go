package engine

import (
	"archive/zip"
	"context"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// Programs to look into a database: phpMyAdmin and Adminer. They lie on the disk and do nothing until somebody opens a
// database with one of them (see datavisit.go).

//go:embed tools/adminer.php
var adminerStart string

//go:embed tools/phpmyadmin.php
var phpMyAdminConf string

// writeStart puts the panel's own file next to a tool. It is looked at again with every visit, because the panel may be
// newer than the tool.
func writeStart(tool, dir string) error {
	name, text := "index.php", adminerStart
	if tool == "phpmyadmin" {
		name, text = "config.inc.php", phpMyAdminConf
	}
	_, err := write(dir+"/"+name, text, 0o644)
	return err
}

// toolPages are the only programs of a tool that may be asked for.
var toolPages = map[string][]string{"adminer": {"index.php"}, "phpmyadmin": {"index.php", "url.php", "js/messages.php"}}

func init() {
	ended := func(name string) { endVisits(context.Background(), func(v *toolVisit) bool { return v.tool == name }) }
	makers["phpmyadmin"] = maker{name: "phpmyadmin", title: "phpMyAdmin", need: 300 << 20, why: noReason, before: toolPHP, find: findPhpMyAdmin, unpack: unpackPhpMyAdmin, changed: ended}
	makers["adminer"] = maker{name: "adminer", title: "Adminer", need: 20 << 20, why: noReason, before: toolPHP, find: findAdminer, unpack: unpackAdminer, changed: ended}
}

// toolPHPVersion is the newest installed PHP these tools run with.
func toolPHPVersion() string {
	best := ""
	files, _ := filepath.Glob("/usr/sbin/php-fpm*")
	for _, f := range files {
		if v := strings.TrimPrefix(filepath.Base(f), "php-fpm"); core.VersionNumber(v) == nil && newer(v, "8.1") >= 0 && newer(v, "8.6") < 0 && newer(v, best) > 0 {
			best = v
		}
	}
	return best
}

// toolPHP makes sure that there is a PHP with everything they need.
func toolPHP(e *Engine, ctx context.Context, log func(string)) error {
	v := toolPHPVersion()
	if v == "" {
		v = "8.4"
	}
	for _, x := range []string{"mysqli", "pgsql", "mongodb", "mbstring"} {
		if !exists("/etc/php/" + v + "/fpm/conf.d/20-" + x + ".ini") {
			return e.installPHP(ctx, v, log)
		}
	}
	return nil
}

func findPhpMyAdmin(ctx context.Context) (from, error) {
	const list = "https://www.phpmyadmin.net/home_page/version.json"
	var in struct{ Version string }
	if err := jsonAt(ctx, list, &in); err != nil {
		return from{}, err
	}
	if !reOwnVersion.MatchString(in.Version) || newer(in.Version, "6") >= 0 {
		return from{}, away(list, fmt.Errorf("version %q", in.Version)) // the next one may want other settings
	}
	f := from{version: in.Version, url: "https://files.phpmyadmin.net/phpMyAdmin/" + in.Version + "/phpMyAdmin-" + in.Version + "-all-languages.tar.gz"}
	raw, err := fetch(ctx, f.url+".sha256", 1<<10)
	if err != nil {
		return f, err
	}
	f.sum, _, _ = strings.Cut(strings.TrimSpace(string(raw)), " ")
	if b, err := hex.DecodeString(f.sum); err != nil || len(b) != 32 {
		return f, away(f.url, errors.New("no checksum"))
	}
	return f, nil
}

func unpackPhpMyAdmin(ctx context.Context, files []string, dir string) error {
	args := []string{"-xzf", files[0], "-C", dir, "--strip-components=1", "--no-same-owner", "--no-same-permissions"}
	for _, p := range []string{"setup", "examples", "doc", "show_config_errors.php"} {
		args = append(args, "--exclude=*-all-languages/"+p)
	}
	return errors.Join(run(ctx, "tar", args...), writeStart("phpmyadmin", dir))
}

func findAdminer(ctx context.Context) (from, error) {
	const list = "https://api.github.com/repos/vrana/adminer/releases/latest"
	var in struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string
			Digest string
			URL    string `json:"browser_download_url"`
		}
	}
	if err := jsonAt(ctx, list, &in); err != nil {
		return from{}, err
	}
	v := strings.TrimPrefix(in.Tag, "v")
	f, zipped := from{version: v}, from{version: v}
	for _, a := range in.Assets {
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok {
			continue
		}
		switch a.Name {
		case "adminer-" + v + ".php":
			f.url, f.sum = a.URL, sum
		case "adminer-" + v + ".zip": // only here is what it needs for MongoDB
			zipped.url, zipped.sum = a.URL, sum
		}
	}
	if !reOwnVersion.MatchString(v) || f.sum == "" || zipped.sum == "" {
		return f, away(list, fmt.Errorf("version %q has no checksums", in.Tag))
	}
	f.also = []from{zipped}
	return f, nil
}

// unpackAdminer also builds the driver for MongoDB, with the program its maker keeps next to it for that. It is the code
// of somebody else, so it runs as nobody, in a folder of its own.
func unpackAdminer(ctx context.Context, files []string, dir string) error {
	work, err := os.MkdirTemp("/var/tmp", "adminer-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	src, out := work+"/src", work+"/out"
	const nobody = 65534
	if err := errors.Join(os.Chmod(work, 0o755), os.Mkdir(src, 0o755), os.Mkdir(out, 0o755), os.Lchown(out, nobody, nobody), unzipTo(files[1], src)); err != nil {
		return err
	}
	build, _ := filepath.Glob(src + "/*/compile.php")
	if len(build) != 1 {
		return errors.New("the archive of Adminer looks different")
	}
	if err := (cmd{name: "setpriv", args: asCustomer(nobody, nobody, "/usr/bin/php"+toolPHPVersion(), "-d", "allow_url_fopen=0", build[0], "drivers"), dir: out}).run(ctx); err != nil {
		return err
	}
	root, err := os.OpenRoot(out)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open("drivers/mongo.php")
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return errors.Join(err, os.WriteFile(dir+"/mongo.php", b, 0o644), copyTool(files[0], dir+"/adminer.php"), writeStart("adminer", dir))
}

// unzipTo unpacks plain files and nothing else.
func unzipTo(file, dir string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	left := int64(100 << 20)
	for _, f := range z.File {
		if !f.Mode().IsRegular() {
			continue
		}
		if !filepath.IsLocal(f.Name) {
			return fmt.Errorf("%q leads out of the archive", f.Name)
		}
		to := filepath.Join(dir, f.Name)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return errors.Join(err, r.Close())
		}
		n, err := io.Copy(w, io.LimitReader(r, left+1))
		if err := errors.Join(err, w.Close(), r.Close()); err != nil {
			return err
		}
		if left -= n; left < 0 {
			return errors.New("the archive is too large")
		}
	}
	return nil
}

func copyTool(a, b string) error {
	raw, err := os.ReadFile(a)
	if err != nil {
		return err
	}
	return os.WriteFile(b, raw, 0o644)
}
