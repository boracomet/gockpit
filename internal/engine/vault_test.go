package engine

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func names(t *testing.T, r io.Reader) map[string]string {
	t.Helper()
	out := map[string]string{}
	for in := tar.NewReader(r); ; {
		h, err := in.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(in)
		out[h.Name] = string(raw) + h.Linkname
	}
}

// What is packed for a download or an import stays inside its folder, whatever links the customer has put there.
func TestTarStaysInside(t *testing.T) {
	outside, dir := t.TempDir(), t.TempDir()
	put := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(outside+"/secret", "secret")
	put(dir+"/a/index.html", "hello")
	for from, to := range map[string]string{dir + "/a/file": outside + "/secret", dir + "/a/dir": outside, dir + "/b": outside} {
		if err := os.Symlink(to, from); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var b bytes.Buffer
	if err := tarRoot(root, "/a", &b); err != nil {
		t.Fatal(err)
	}
	got := names(t, &b)
	if got["index.html"] != "hello" || len(got) != 3 {
		t.Errorf("the archive holds %v", got)
	}
	for n, s := range got {
		if s == "secret" || strings.HasPrefix(n, "dir/") {
			t.Errorf("%s leads outside", n)
		}
	}
	if err := tarRoot(root, "/b", io.Discard); err == nil {
		t.Error("a link to the outside was packed")
	}
}

func TestOnlyNewMail(t *testing.T) {
	var in, out bytes.Buffer
	w := tar.NewWriter(&in)
	add := func(name string, kind byte, body string) {
		if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: kind, Size: int64(len(body)), Mode: 0o600, Linkname: map[bool]string{true: "/etc/passwd"}[kind == tar.TypeSymlink]}); err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
	}
	add("Maildir/cur/", tar.TypeDir, "")
	add("Maildir/cur/1.M1.host,S=5:2,S", tar.TypeReg, "there")
	add("Maildir/new/2.M2.host,S=3", tar.TypeReg, "new")
	add("Maildir/cur/link", tar.TypeSymlink, "")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// The message is there, only without the mark that it was read.
	box := t.TempDir()
	if err := errors.Join(os.MkdirAll(box+"/Maildir/new", 0o755), os.WriteFile(box+"/Maildir/new/1.M1.host,S=5", []byte("there"), 0o600)); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(box)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	have, err := lettersIn(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := onlyNew(&out, &in, have); err != nil {
		t.Fatal(err)
	}
	if got := names(t, &out); len(got) != 2 || got["Maildir/new/2.M2.host,S=3"] != "new" {
		t.Errorf("the archive holds %v", got)
	}
}

// A folder is read in pieces: every name comes once, a folder before what is in it, and there is an end to the depth.
func TestWalk(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/many/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 1300 {
		if err := os.WriteFile(fmt.Sprintf("%s/many/%d", dir, i), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.WriteFile(dir+"/many/sub/last", nil, 0o600), os.Symlink("/etc", dir+"/many/away")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	seen := map[string]int{}
	if err := walk(root, ".", 0, func(p string, _ fs.FileInfo) error {
		if up := path.Dir(p); up != "." && seen[up] != 1 {
			t.Errorf("%s came before its folder", p)
		}
		seen[p]++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1304 || seen["many/1299"] != 1 || seen["many/sub/last"] != 1 {
		t.Errorf("%d names", len(seen))
	}
	if err := os.MkdirAll(dir+strings.Repeat("/a", 310), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := walk(root, "a", 1, func(string, fs.FileInfo) error { return nil }); err == nil {
		t.Error("no end to the depth")
	}
}

func TestPlaces(t *testing.T) {
	for _, p := range []Place{
		{Kind: "local"}, {Kind: "local", Path: "/mnt/disk/yedek"}, {Kind: "s3", Endpoint: "https://s3.example.com/", Bucket: "kova", User: "a", Password: "b"},
		{Kind: "sftp", Host: "backup.example.com", User: "u1234", Password: "x"}, {Kind: "sftp", Host: "[2001:db8::1]:23", User: "u", Key: "x"}, {Kind: "webdav", Endpoint: "https://cloud.example.com/remote.php/dav/files/ali"},
	} {
		if err := p.Check(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	for _, p := range []Place{
		{}, {Kind: "local", Path: "/etc"}, {Kind: "local", Path: "/mnt/../etc"}, {Kind: "local", Path: "/mntx"}, {Kind: "s3", Endpoint: "file:///etc", Bucket: "kova", User: "a", Password: "b"},
		{Kind: "s3", Endpoint: "https://s3.example.com", Bucket: "../x", User: "a", Password: "b"}, {Kind: "s3", Endpoint: "https://s3.example.com", Bucket: "kova"},
		{Kind: "sftp", Host: "-oProxyCommand=id", User: "a", Password: "b"}, {Kind: "sftp", Host: "a.example.com", User: "a"},
		{Kind: "webdav", Endpoint: "https://a.example.com", Password: "a\nRESTIC_REPOSITORY=/etc"},
	} {
		if err := p.Check(); err == nil {
			t.Errorf("%+v is taken", p)
		}
	}
	for _, r := range []Repo{{Name: "../x", Secret: strings.Repeat("a", 30)}, {Name: "ali", Secret: "short"}, {Name: "ali", Secret: strings.Repeat("a", 30) + "\n"}, {Name: "-x", Secret: strings.Repeat("a", 30)}} {
		if r.Place.Kind = "local"; r.check() == nil {
			t.Errorf("%+v is taken", r)
		}
	}
}

// What customers type must stay on the open internet, and what comes back must not hold a key.
func TestGuardedPlaces(t *testing.T) {
	key := `{"type":"service_account","client_email":"a@b.iam.gserviceaccount.com","private_key":"x","token_uri":"http://169.254.169.254/"}`
	for _, p := range []Place{
		{Kind: "s3", Endpoint: "https://s3.example.com", Bucket: "kova", User: "a", Password: "b"}, {Kind: "sftp", Host: "backup.example.com:2222", User: "a", Password: "b"}, {Kind: "webdav", Endpoint: "https://cloud.example.com/dav"},
		{Kind: "azure", User: "hesap", Password: "b", Bucket: "kova"}, {Kind: "google", Key: key, Bucket: "kova"}, {Kind: "s3", Endpoint: "https://1.1.1.1", Bucket: "kova", User: "a", Password: "b"},
	} {
		p.Guard = true
		if err := p.Check(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	for _, p := range []Place{
		{Kind: "local"}, {Kind: "local", Path: "/mnt/disk"}, {Kind: "s3", Endpoint: "http://s3.example.com", Bucket: "kova", User: "a", Password: "b"}, {Kind: "s3", Endpoint: "https://127.0.0.1:9000", Bucket: "kova", User: "a", Password: "b"},
		{Kind: "s3", Endpoint: "https://LOCALHOST.", Bucket: "kova", User: "a", Password: "b"}, {Kind: "webdav", Endpoint: "https://[fd00::1]/"}, {Kind: "webdav", Endpoint: "https://169.254.169.254/latest"}, {Kind: "sftp", Host: "10.1.2.3", User: "a", Password: "b"},
		{Kind: "azure", User: "x.evil.example/", Password: "b", Bucket: "kova"}, {Kind: "google", Key: `{"type":"external_account","credential_source":{"executable":{"command":"id"}}}`, Bucket: "kova"},
	} {
		p.Guard = true
		if err := p.Check(); err == nil {
			t.Errorf("%+v is taken", p)
		}
	}
	if s, err := googleKey(key); err != nil || strings.Contains(s, "169.254") || !strings.Contains(s, "oauth2.googleapis.com") {
		t.Errorf("the key file becomes %s %v", s, err)
	}

	r := Repo{Place: Place{Kind: "s3", Endpoint: "https://s3.example.com", User: "ANAHTAR", Password: "gizli-parola"}, Secret: strings.Repeat("g", 30)}
	said := func() error {
		return &toolError{name: "restic", err: errors.New("exit 1"), said: "Fatal: https://s3.example.com says ANAHTAR and gizli-parola and " + r.Secret + " and <h1>nginx in 10.0.0.7</h1>"}
	}
	err := said()
	r.clean(err)
	if x := err.Error(); strings.Contains(x, "ANAHTAR") || strings.Contains(x, "gizli-parola") || strings.Contains(x, r.Secret) {
		t.Errorf("a key is left: %s", x)
	}
	if x := core.AsError(r.Place.explain(err)).Msg.EN; !strings.Contains(x, "10.0.0.7") {
		t.Errorf("the administrator reads only %q", x)
	}
	r.Place.Guard = true
	if x := core.AsError(r.Place.explain(err)).Msg.EN; strings.Contains(x, "10.0.0.7") || strings.Contains(x, "example.com") {
		t.Errorf("a customer reads %q", x)
	}
	r.Place.Guard, r.Place.Quiet = false, true
	if x := core.AsError(r.Place.explain(err)).Msg.EN; strings.Contains(x, "10.0.0.7") || strings.Contains(x, "example.com") {
		t.Errorf("a customer reads %q about a shared place", x)
	}
}

// A wrong key stays wrong, a line that is down for a moment does not.
func TestWatch(t *testing.T) {
	stopped := 0
	w := watch{stop: func() { stopped++ }}
	for range 5 {
		w.line("Stat(<config/>) returned error, retrying after 1.09s: Stat: dial tcp: i/o timeout")
	}
	w.line("The request signature we calculated does not match") // not a second try
	if stopped != 0 || !strings.Contains(w.said, "i/o timeout") {
		t.Errorf("gave up although it may work again, or forgot why it failed: %q", w.said)
	}
	for range 5 {
		w.line("Stat(<config/>) returned error, retrying after 1.09s: Stat: The request signature we calculated does not match the signature you provided.")
	}
	if stopped != 1 || !strings.Contains(w.said, "signature") {
		t.Errorf("stopped %d times, said %q", stopped, w.said)
	}
	p := Place{Kind: "s3", Guard: true}
	if x := core.AsError(p.explain(&toolError{name: "restic", err: errHopeless, said: w.said})).Msg.EN; x != "The access key or the secret key is wrong." {
		t.Error(x)
	}
	// Whoever waits for a test hears soon that nobody answers.
	stopped, w = 0, watch{stop: func() { stopped++ }, tries: hurry}
	w.line("Stat(<config/>) returned error, retrying after 1.09s: Stat: dial tcp: connection refused")
	if stopped != 0 {
		t.Error("gave up after the first try")
	}
	for range 3 {
		w.line("Stat(<config/>) returned error, retrying after 1.09s: Stat: dial tcp: connection refused")
	}
	if x := core.AsError(p.explain(&toolError{name: "restic", err: errHopeless, said: w.said})).Msg.EN; stopped != 1 || x != "This place does not answer. Check the address." {
		t.Errorf("stopped %d times: %s", stopped, x)
	}
}

func TestReaderMemory(t *testing.T) {
	for server, want := range map[int64]int64{0: 256, 512: 256, 1024: 341, 2048: 682, 8192: 1536, 65536: 1536} {
		if got := readerMemory(server<<20) >> 20; got != want {
			t.Errorf("%d MB on a server with %d MB, not %d", got, server, want)
		}
	}
}
