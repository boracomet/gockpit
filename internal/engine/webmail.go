package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Mail in the browser: one Roundcube for everybody, behind the door. It is no more trusted than a visitor: it holds the
// password of a mailbox only while its owner is signed in, and there is no password that opens them all.

const (
	cubeDir     = brand.Opt + "/webmail"
	cubeNow     = cubeDir + "/now" // leads to the folder of the version in use
	cubeDB      = doorHome + "/webmail.db"
	cubeRelease = "https://api.github.com/repos/roundcube/roundcubemail/releases/latest"
	ticketFile  = "/etc/dovecot/panel-tickets"
	ticketLife  = 24 * time.Hour
)

// What a mailbox does not need, and what could only open doors.
var cubeAway = []string{"installer", "public_html/installer.php", "docs", "plugins/debug_logger", "plugins/enigma", "plugins/http_authentication", "plugins/krb_authentication", "plugins/autologon", "plugins/squirrelmail_usercopy", "plugins/password", "plugins/example_addressbook", "plugins/filesystem_attachments/tests"}

func cubeVersion() string {
	to, err := os.Readlink(cubeNow)
	if err != nil {
		return ""
	}
	return filepath.Base(to)
}

var reCube = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)

// newestOf asks GitHub for the last version of something, which also tells the SHA-256 of its archive.
func newestOf(ctx context.Context, api, from string, file func(tag string) string) (version, url, sum string, err error) {
	raw, err := fetch(ctx, api, 2<<20)
	if err != nil {
		return "", "", "", err
	}
	var r struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", "", "", err
	}
	for _, a := range r.Assets {
		if s, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && reCube.MatchString(r.Tag) && a.Name == file(r.Tag) && strings.HasPrefix(a.URL, from) {
			return r.Tag, a.URL, s, nil
		}
	}
	return "", "", "", away(api, errors.New("no archive with a checksum"))
}

// freshCube brings Roundcube to its newest version. When that one does not answer, the old one comes back.
func (e *Engine) freshCube(ctx context.Context, log func(string)) error {
	version, url, sum, err := newestOf(ctx, cubeRelease, "https://github.com/roundcube/", func(tag string) string { return "roundcubemail-" + tag + "-complete.tar.gz" })
	if err != nil {
		return err
	}
	was := cubeVersion()
	if was != "" && newer(version, was) <= 0 {
		return nil
	}
	log("› Roundcube " + version)
	dir := cubeDir + "/" + version
	if err := os.MkdirAll(cubeDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(cubeDir, ".new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	raw, err := fetch(ctx, url, 100<<20)
	if err != nil {
		return err
	}
	if err := sameSum(url, raw, sum); err != nil {
		return err
	}
	if _, err := write(tmp+"/archive.tar.gz", string(raw), 0o600); err != nil {
		return err
	}
	raw = nil
	if err := os.Mkdir(tmp+"/files", 0o755); err != nil {
		return err
	}
	if err := run(ctx, "tar", "-xzf", tmp+"/archive.tar.gz", "-C", tmp+"/files", "--strip-components=1", "--no-same-owner", "--no-same-permissions"); err != nil {
		return err
	}
	for _, f := range cubeAway {
		if err := os.RemoveAll(tmp + "/files/" + f); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Rename(tmp+"/files", dir); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := cubeFiles(dir); err != nil {
		return err
	}
	keep := doorHome + "/before.db"
	if was != "" {
		if err := asDoor(ctx, "cp", "-f", cubeDB, keep); err != nil {
			return err
		}
	}
	back := func(why error) error {
		if was == "" {
			return errors.Join(why, os.Remove(cubeNow))
		}
		slog.Error("the new version of webmail does not work, the old one stays", "version", version, "err", why)
		return errors.Join(why, cubeLink(was), asDoor(ctx, "cp", "-f", keep, cubeDB), systemctl(ctx, "restart", doorPHP), os.RemoveAll(dir))
	}
	if err := cubeLink(version); err != nil {
		return err
	}
	// An empty file becomes a database by itself at the first look, so this is right for a new one as well.
	if err := cubePHP(ctx, "initdb.sh", "--update", "--dir="+dir+"/SQL"); err != nil {
		return back(err)
	}
	if err := systemctl(ctx, "restart", doorPHP); err != nil {
		return back(err)
	}
	if err := cubeAnswers(ctx); err != nil {
		return back(err)
	}
	if was != "" {
		return errors.Join(os.RemoveAll(cubeDir+"/"+was), asDoor(ctx, "rm", "-f", keep))
	}
	return nil
}

func cubeLink(version string) error {
	tmp := cubeNow + ".new"
	_ = os.Remove(tmp)
	if err := os.Symlink(version, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, cubeNow)
}

// forgetCube deletes what webmail kept for a mailbox: contacts, signatures, settings.
func forgetCube(ctx context.Context, address string) {
	if cubeVersion() != "" {
		_ = cubePHP(ctx, "deluser.sh", "--host=localhost", address) // somebody who never came is an error for it
	}
}

// asDoor runs something as the user of the door.
func asDoor(ctx context.Context, name string, args ...string) error {
	return run(ctx, "runuser", append([]string{"-u", doorUser, "--", name}, args...)...)
}

func cubePHP(ctx context.Context, script string, args ...string) error {
	return asDoor(ctx, "env", append([]string{"ROUNDCUBE_CONFIG_DIR=" + doorEtc + "/webmail", "PHP_INI_SCAN_DIR=" + doorEtc + "/php.d", "/usr/bin/php" + doorVersion(), "-d", "open_basedir=", cubeNow + "/bin/" + script}, args...)...)
}

// cubeAnswers looks whether the page to sign in comes.
func cubeAnswers(ctx context.Context) error {
	var err error
	for range 20 {
		var req *http.Request
		if req, err = http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(doorPort)+"/?_task=login", nil); err != nil {
			return err
		}
		req.Host = "webmail.localhost"
		var res *http.Response
		if res, err = (&http.Client{Timeout: 10 * time.Second}).Do(req); err == nil {
			b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && strings.Contains(string(b), "rcmloginuser") {
				return nil
			}
			err = fmt.Errorf("webmail answers with %d", res.StatusCode)
		}
		time.Sleep(300 * time.Millisecond)
	}
	return err
}

// cubeFiles writes the settings and the plugin of the panel.
func cubeFiles(dir string) (changed bool, err error) {
	secret, e := load[string]("mail", "webmail")
	if e != nil {
		secret = core.Secret(24)
		if err := save("mail", "webmail", secret); err != nil {
			return false, err
		}
	}
	put := func(path, text string, mode os.FileMode) {
		if err == nil {
			var c bool
			if c, err = write(path, text, mode); err == nil {
				err = ownedBy(path, 0, doorGroup())
			}
			changed = changed || c
		}
	}
	fill := strings.NewReplacer("{{etc}}", doorEtc, "{{home}}", doorHome, "{{secret}}", secret[:24], "{{now}}", cubeNow, "{{db}}", cubeDB)
	put(doorEtc+"/webmail/config.inc.php", fill.Replace(cubeConfig), 0o640)
	for _, f := range []string{"defaults.inc.php", "mimetypes.php"} {
		put(doorEtc+"/webmail/"+f, "<?php\n\nreturn require '"+cubeNow+"/config/"+f+"';\n", 0o644)
	}
	if dir == "" {
		return changed, err
	}
	for from, to := range map[string]string{"panel.php": "panel.php", "localization/en_US.inc": "localization/en_US.inc", "localization/tr_TR.inc": "localization/tr_TR.inc"} {
		raw, e := doorFiles.ReadFile("door/plugin/" + from)
		if e != nil {
			return changed, e
		}
		put(dir+"/plugins/panel/"+to, fill.Replace(string(raw)), 0o644)
	}
	return changed, err
}

const cubeConfig = `<?php

// Written by the panel. Changes in this file are lost.
$config = [];
$config['db_dsnw'] = 'sqlite:///{{db}}?mode=0600';
$config['imap_host'] = 'localhost:143';
$config['imap_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
$config['smtp_host'] = 'tls://localhost:587';
$config['smtp_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
$config['smtp_user'] = '%u';
$config['smtp_pass'] = '%p';
$config['des_key'] = '{{secret}}';
$config['product_name'] = 'Webmail';
$config['support_url'] = '';
$config['username_domain'] = '';
$config['plugins'] = ['panel', 'archive', 'zipdownload', 'markasjunk', 'newmail_notifier', 'subscriptions_option'];
$config['skin'] = 'elastic';
$config['temp_dir'] = '{{home}}/temp';
$config['log_driver'] = 'stdout';
$config['session_lifetime'] = 60;
$config['session_name'] = 'webmail';
$config['use_https'] = true;
$config['login_rate_limit'] = 5;
$config['login_autocomplete'] = 2;
$config['proxy_whitelist'] = ['127.0.0.1'];
$config['create_default_folders'] = true;
$config['identities_level'] = 3;
$config['mime_types'] = '/etc/mime.types';
$config['max_message_size'] = '40M';
$config['enable_spellcheck'] = false;
$config['message_show_email'] = true;
$config['skip_deleted'] = true;
$config['check_all_folders'] = true;
$config['show_images'] = 0;
$config['http_received_header'] = false;
$config['useragent'] = 'Webmail';
`

// Tickets

type ticket struct {
	Password string `json:"password"`
	Until    int64  `json:"until"`
}

// ticket lets the owner of a mailbox into webmail without the password: Dovecot gets a second one for a day that works
// from this machine only, and webmail a note of it that it can use once.
func (e *Engine) ticket(address string) (string, error) {
	m, err := mailState()
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(m.Boxes, func(b core.Mailbox) bool { return b.Address == address && !b.Off }) {
		return "", core.ErrNotFound
	}
	if cubeVersion() == "" {
		return "", core.Conflict(core.T("Mail in the browser is not installed on this server. An administrator finds it under Programs.", "Tarayıcıda e-posta bu sunucuda kurulu değil. Yönetici onu Programlar sayfasında bulur."))
	}
	password, err := e.dayPassword(m, address)
	if err != nil {
		return "", err
	}
	code := core.Secret(40)
	dir := doorEtc + "/tickets"
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	if err := ownedBy(dir, 0, doorGroup()); err != nil {
		return "", err
	}
	old, _ := os.ReadDir(dir)
	for _, f := range old {
		if i, err := f.Info(); err == nil && time.Since(i.ModTime()) > time.Minute {
			_ = os.Remove(dir + "/" + f.Name())
		}
	}
	raw, err := json.Marshal(map[string]any{"user": address, "password": password, "until": time.Now().Unix() + 60})
	if err != nil {
		return "", err
	}
	file := dir + "/" + sha(code)
	if _, err := write(file, string(raw), 0o640); err != nil {
		return "", err
	}
	time.AfterFunc(time.Minute, func() { _ = os.Remove(file) })
	return code, ownedBy(file, 0, doorGroup())
}

// dayPassword is the second password of a mailbox. One that is in use stays, so an open window keeps working.
func (e *Engine) dayPassword(m core.MailState, address string) (string, error) {
	all, err := load[map[string]ticket]("mail", "tickets")
	if err != nil {
		all = map[string]ticket{}
	}
	t := all[address]
	if t.Until < time.Now().Unix() {
		t.Password = core.Secret(40)
	}
	t.Until = time.Now().Add(ticketLife).Unix()
	all[address] = t
	return t.Password, putTickets(m, all)
}

// putTickets writes the second passwords of mailboxes that are there and on.
func putTickets(m core.MailState, all map[string]ticket) error {
	on := map[string]bool{}
	for _, b := range m.Boxes {
		on[b.Address] = !b.Off
	}
	var out strings.Builder
	for _, a := range sortedKeys(keysOf(all)) {
		if t := all[a]; !on[a] || t.Until < time.Now().Unix() {
			delete(all, a)
			continue
		}
		fmt.Fprintf(&out, "%s:{SHA256.HEX}%s::::::allow_nets=127.0.0.1/32,::1/128\n", a, sha(all[a].Password))
	}
	if err := save("mail", "tickets", all); err != nil {
		return err
	}
	if _, err := write(ticketFile, out.String(), 0o640); err != nil {
		return err
	}
	return ownedBy(ticketFile, 0, groupOf("dovecot"))
}

func keysOf[T any](m map[string]T) map[string]string {
	out := map[string]string{}
	for k := range m {
		out[k] = ""
	}
	return out
}

// dropTickets ends the second passwords of some mailboxes.
func dropTickets(m core.MailState, gone []string) error {
	all, err := load[map[string]ticket]("mail", "tickets")
	if err != nil {
		all = map[string]ticket{}
	}
	for _, a := range gone {
		delete(all, a)
	}
	return putTickets(m, all)
}

// opens tells whether a password is right for a mailbox. local also takes the second one.
func opens(ctx context.Context, address, password string, local bool) bool {
	if _, err := core.Email("address", address); err != nil || password == "" || len(password) > 1000 || strings.ContainsAny(password, "\r\n\x00") {
		return false
	}
	from := "192.0.2.1" // an address of nobody
	if local {
		from = "127.0.0.1"
	}
	// The password goes in through the front, not into the list of processes.
	err := cmd{name: "doveadm", args: []string{"auth", "test", "-x", "rip=" + from, address}, in: strings.NewReader(password + "\n")}.run(ctx)
	return err == nil
}

// leftWebmail reads the note that webmail left for somebody who goes from there to the panel. The folder belongs to
// webmail, so nothing in it is believed: the password in the note has to open the mailbox.
func leftWebmail(ctx context.Context, code string) (string, error) {
	root, err := os.OpenRoot(doorHome)
	if err != nil {
		return "", core.ErrNotFound
	}
	defer root.Close()
	name := "back/" + sha(code)
	f, i, err := (&box{Root: root}).open(name)
	if err != nil {
		return "", core.ErrLogin
	}
	defer f.Close()
	if time.Since(i.ModTime()) > 2*time.Minute {
		return "", core.ErrLogin
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4096))
	_ = root.Remove(name)
	var n struct{ User, Password string }
	if err != nil || json.Unmarshal(raw, &n) != nil || !opens(ctx, n.User, n.Password, true) {
		return "", core.ErrLogin
	}
	return strings.ToLower(n.User), nil
}

func (e *Engine) webmailOps() {
	add(e, "mail.ticket", func(ctx context.Context, in struct{ Address string }, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		code, err := e.ticket(in.Address)
		if err != nil {
			return nil, err
		}
		own := []string{}
		for _, d := range doors() {
			if d.ID == 0 {
				own = d.Names()
			}
		}
		return core.MailTicket{Code: code, Hosts: own}, nil
	})
	add(e, "mail.back", func(ctx context.Context, in struct{ Code string }, _ func(string)) (any, error) {
		return leftWebmail(ctx, in.Code)
	})
	add(e, "mail.check", func(ctx context.Context, in struct{ Address, Password string }, _ func(string)) (any, error) {
		return opens(ctx, in.Address, in.Password, false), nil
	})
}

// keepCube looks once a day for a new version, at a time of its own, so that not all servers of the world ask at once.
func (e *Engine) keepCube(ctx context.Context) {
	wait := time.Duration(cmp.Or(time.Now().UnixNano()%int64(3*time.Hour), 1)) + 10*time.Minute
	if hasDoor() && (cubeVersion() == "" || davVersion() == "") { // it did not come, or this program is newer than what lies here
		wait = wait/20 + time.Minute
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = 24 * time.Hour
		if hasDoor() {
			if err := e.freshCube(ctx, func(string) {}); err != nil {
				slog.Warn("webmail not updated", "err", err)
			}
			if err := e.freshDav(ctx, func(string) {}); err != nil {
				slog.Warn("calendars not updated", "err", err)
			}
			davTidy()
		}
	}
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
