package engine

import (
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
)

// Backups are kept by restic (https://restic.net): only changed pieces travel, everything is encrypted before it leaves
// the server, and the same program knows this server, S3 and SFTP. The checksums are those of its release page.

const resticVersion = "0.20.0"

var resticSums = map[string]string{
	"amd64": "0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7",
	"arm64": "1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef",
}

func resticBin() string { return brand.Opt + "/restic/restic-" + resticVersion }

var resticOnce sync.Mutex

func needRestic(ctx context.Context) error {
	resticOnce.Lock()
	defer resticOnce.Unlock()
	if exists(resticBin()) {
		return nil
	}
	name := "restic_" + resticVersion + "_linux_" + runtime.GOARCH + ".bz2"
	url := "https://github.com/restic/restic/releases/download/v" + resticVersion + "/" + name
	raw, err := fetch(ctx, url, 60<<20)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	if want := resticSums[runtime.GOARCH]; want == "" || hex.EncodeToString(sum[:]) != want {
		return &core.Error{Status: 502, Code: "checksum", Msg: core.Tf("%s is not the file its maker published. Nothing was installed.", "%s, yayıncısının yayımladığı dosya değil. Hiçbir şey kurulmadı.", url)}
	}
	dir := filepath.Dir(resticBin())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, bzip2.NewReader(bytes.NewReader(raw)))
	if err = errors.Join(err, f.Chmod(0o755), f.Sync(), f.Close()); err != nil {
		return err
	}
	old, _ := filepath.Glob(dir + "/restic-*")
	if err := os.Rename(f.Name(), resticBin()); err != nil {
		return err
	}
	return drop(old...)
}

// Place is somewhere backups lie.
type Place struct {
	Kind     string `json:"kind"`               // local, s3, sftp or webdav
	Path     string `json:"path,omitempty"`     // a folder there
	Endpoint string `json:"endpoint,omitempty"` // the address of S3 and WebDAV
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Host     string `json:"host,omitempty"` // of SFTP, with the port
	User     string `json:"user,omitempty"` // for S3 the access key
	Password string `json:"password,omitempty"`
	Key      string `json:"key,omitempty"`      // a private SSH key instead of a password
	HostKey  string `json:"host_key,omitempty"` // the SFTP server has to show this one
}

// Repo is the collection of one account at a place. Its password never leaves the panel and the engine.
type Repo struct {
	Place  Place  `json:"place"`
	Name   string `json:"name"`
	Secret string `json:"secret"`
}

var (
	reRepo   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,40}$`)
	reBucket = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,62}$`)
	reSnap   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reRegion = regexp.MustCompile(`^[A-Za-z0-9-]{0,40}$`)
)

const placeMark = "." + brand.Bin + "-place"

var vaultDir = brand.Backups + "/vault"

// Check cleans a place. A folder on this server may only lie where disks are mounted.
func (p *Place) Check() (err error) {
	for _, v := range []string{p.User, p.Password, p.Endpoint, p.HostKey} {
		if len(v) > 4000 || strings.ContainsFunc(v, func(r rune) bool { return r < 32 || r == 127 }) {
			return core.Bad("password", core.T("This password cannot be used.", "Bu parola kullanılamaz."))
		}
	}
	abs := strings.HasPrefix(p.Path, "/")
	if p.Path != "" {
		if p.Path, err = core.PlainPath("path", p.Path); err != nil {
			return err
		}
		if p.Path == "." {
			p.Path = ""
		}
	}
	switch p.Kind {
	case "local":
		if p.Path == "" {
			return nil
		}
		p.Path = "/" + p.Path
		if !slices.ContainsFunc([]string{"/mnt/", "/media/", "/srv/", "/backup/", "/backups/"}, func(s string) bool { return strings.HasPrefix(p.Path+"/", s) }) {
			return core.Bad("path", core.T("Choose a folder below /mnt, /media, /srv or /backup.", "/mnt, /media, /srv ya da /backup altında bir klasör seçin."))
		}
		return nil
	case "s3":
		if p.Endpoint, err = core.Target("endpoint", p.Endpoint); err != nil {
			return err
		}
		p.Endpoint = strings.TrimSuffix(p.Endpoint, "/")
		if !reBucket.MatchString(p.Bucket) {
			return core.Bad("bucket", core.T("Write the name of the bucket.", "Kovanın adını yazın."))
		}
		if !reRegion.MatchString(p.Region) {
			return core.Bad("region", core.T("Write a region such as eu-central-1, or leave it empty.", "eu-central-1 gibi bir bölge yazın ya da boş bırakın."))
		}
		if p.User == "" || p.Password == "" {
			return core.Bad("user", core.T("The storage needs an access key and a secret key.", "Depolama için erişim anahtarı ve gizli anahtar gerekir."))
		}
		return nil
	case "sftp":
		if p.Host, err = bridge.Address(p.Host); err != nil {
			return err
		}
		if abs {
			p.Path = "/" + p.Path
		}
		if err := core.LoginName("user", p.User); err != nil {
			return err
		}
		if len(p.Key) > 20_000 || p.Password == "" && p.Key == "" {
			return core.Bad("password", core.T("Write a password or paste a private key.", "Bir parola yazın ya da özel anahtar yapıştırın."))
		}
		return nil
	case "webdav":
		p.Endpoint, err = core.Target("endpoint", p.Endpoint)
		return err
	}
	return core.Bad("kind", core.T("Choose a kind of place.", "Bir yer türü seçin."))
}

func (r *Repo) check() error {
	if err := r.Place.Check(); err != nil {
		return err
	}
	if !reRepo.MatchString(r.Name) || len(r.Secret) < 20 || strings.ContainsAny(r.Secret, "\r\n\x00") {
		return core.ErrDenied
	}
	return nil
}

func (r Repo) folder() string {
	if r.Place.Path == "" {
		return filepath.Join(vaultDir, r.Name)
	}
	return filepath.Join(r.Place.Path, r.Name)
}

// mounted makes sure that a disk is really there, or the backups would quietly fill the disk below it.
func (r Repo) mounted() error {
	if r.Place.Kind != "local" {
		return nil
	}
	if r.Place.Path == "" {
		return os.MkdirAll(r.folder(), 0o700)
	}
	// Somebody may have put a link there since the place was made.
	if real, err := filepath.EvalSymlinks(r.Place.Path); err != nil || real != r.Place.Path || !exists(r.Place.Path+"/"+placeMark) {
		return core.Conflict(core.Tf("The disk at %s is not there. Mount it and try again.", "%s konumundaki disk yerinde değil. Bağlayıp yeniden deneyin.", r.Place.Path))
	}
	return os.MkdirAll(r.folder(), 0o700)
}

// job is one run of restic. It sees nothing of this server but what is listed here: a customer who swaps folders for
// links while it reads cannot lead it anywhere else.
type job struct {
	see    []string // from:to, only to look at
	change []string // from:to
	in     io.Reader
	out    io.Writer
	log    func(string)
	uid    string // somebody else than root
	most   time.Duration
}

const cacheDir = "/var/cache/" + brand.Bin + "/restic"

func (r Repo) once(ctx context.Context, j job, args ...string) error {
	env := map[string]string{"RESTIC_PASSWORD": r.Secret, "RESTIC_CACHE_DIR": "/cache", "RESTIC_PROGRESS_FPS": "0.5", "TMPDIR": "/tmp", "HOME": "/tmp", "GOMAXPROCS": "2"}
	see := append([]string{resticBin(), "-/etc/resolv.conf", "-/etc/hosts", "-/etc/nsswitch.conf", "/etc/ssl/certs"}, j.see...)
	change := slices.Clone(j.change)
	p := r.Place
	switch p.Kind {
	case "local":
		env["RESTIC_REPOSITORY"] = "/repo"
		args = append([]string{"--no-cache"}, args...)
		if j.uid == "" {
			change = append(change, r.folder()+":/repo")
		} else {
			see = append(see, r.folder()+":/repo")
		}
	case "s3":
		env["RESTIC_REPOSITORY"] = "s3:" + p.Endpoint + "/" + path.Join(p.Bucket, p.Path, r.Name)
		env["AWS_ACCESS_KEY_ID"], env["AWS_SECRET_ACCESS_KEY"] = p.User, p.Password
		if p.Region != "" {
			env["AWS_DEFAULT_REGION"] = p.Region
		}
	case "sftp":
		env["RESTIC_REPOSITORY"] = "sftp:x:" + path.Join(p.Path, r.Name)
		args = append([]string{"-o", "sftp.command=/bridge bridge sftp"}, args...)
		env["BRIDGE_HOST"], env["BRIDGE_USER"], env["BRIDGE_PASSWORD"], env["BRIDGE_HOST_KEY"] = p.Host, p.User, p.Password, p.HostKey
		env["BRIDGE_KEY"] = base64.StdEncoding.EncodeToString([]byte(p.Key))
	case "webdav":
		env["RESTIC_REPOSITORY"] = "rclone:x"
		args = append([]string{"-o", "rclone.program=/bridge", "-o", "rclone.args=bridge webdav"}, args...)
		env["BRIDGE_HOST"], env["BRIDGE_USER"], env["BRIDGE_PASSWORD"] = strings.TrimSuffix(p.Endpoint, "/")+"/"+path.Join(p.Path, r.Name), p.User, p.Password
	}
	if p.Kind != "local" {
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			return err
		}
		change = append(change, cacheDir+":/cache")
		self, err := os.Executable()
		if err != nil {
			return err
		}
		see = append(see, self+":/bridge")
	}
	// Everybody can ask systemd for the variables of a unit, but not read this file.
	var lines strings.Builder
	for _, k := range sortedKeys(env) {
		lines.WriteString(k + "=" + quote(env[k]) + "\n")
	}
	word := core.Secret(8)
	file := brand.Run + "/vault/" + word
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(lines.String()), 0o600); err != nil {
		return err
	}
	defer os.Remove(file)
	unit := brand.Bin + "-vault-" + word + ".service"
	run := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + unit}
	if j.most == 0 {
		j.most = 24 * time.Hour
	}
	who := "CapabilityBoundingSet=CAP_DAC_READ_SEARCH"
	if j.uid != "" {
		run = append(run, "--uid="+j.uid, "--gid="+j.uid, "-p", "AmbientCapabilities=CAP_DAC_READ_SEARCH")
	}
	for _, x := range append([]string{who, "EnvironmentFile=" + file, "TemporaryFileSystem=/", "BindReadOnlyPaths=" + strings.Join(see, " "), "BindPaths=" + strings.Join(change, " "),
		fmt.Sprintf("RuntimeMaxSec=%d", int(j.most.Seconds())), "Nice=10", "CPUWeight=30", "IOWeight=30", "IOSchedulingClass=idle"}, lockedDown...) {
		if x != "BindPaths=" {
			run = append(run, "-p", x)
		}
	}
	err := cmd{name: "systemd-run", args: append(append(run, resticBin(), "--json"), args...), in: j.in, out: j.out, log: j.log}.run(ctx)
	if ctx.Err() != nil { // the unit does not belong to systemd-run and would go on
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = systemctl(stop, "stop", unit)
	}
	return err
}

// What restic says with the number it ends with.
const (
	resticPartly  = 3
	resticNoRepo  = 10
	resticLocked  = 11
	resticNotOurs = 12
)

func exitCode(err error) int {
	var x *exec.ExitError
	if errors.As(err, &x) {
		return x.ExitCode()
	}
	return 0
}

// do runs restic and clears up what usually stands in the way. Only one run at a time changes a collection, so a lock
// that is still there was left by a run that died. first makes a new collection where there is none.
func (r Repo) do(ctx context.Context, first bool, j job, args ...string) error {
	if err := r.check(); err != nil {
		return err
	}
	if err := errors.Join(needRestic(ctx), r.mounted()); err != nil {
		return err
	}
	if first && j.in != nil {
		// What comes from a stream can only be read once, so the collection has to be there before.
		if err := r.do(ctx, true, job{out: io.Discard, most: 10 * time.Minute}, "cat", "config"); err != nil {
			return err
		}
	}
	err := r.once(ctx, j, args...)
	switch exitCode(err) {
	case resticNoRepo:
		if !first {
			return core.ErrNotFound.With(err)
		}
		if err = r.once(ctx, job{out: io.Discard, most: 10 * time.Minute}, "init"); err == nil {
			err = r.once(ctx, j, args...)
		}
	case resticLocked:
		if err = r.once(ctx, job{out: io.Discard, most: 10 * time.Minute}, "unlock", "--remove-all"); err == nil {
			err = r.once(ctx, j, args...)
		}
	}
	return placeError(err)
}

// placeError says in plain words why a place did not do what it should.
func placeError(err error) error {
	var te *toolError
	if !errors.As(err, &te) {
		return err
	}
	said := te.said
	for _, w := range []struct {
		words string
		msg   core.Text
	}{
		{"wrong password or no key found", core.T("There are backups at this place that this panel cannot open. Choose another folder.", "Bu yerde bu panelin açamadığı yedekler var. Başka bir klasör seçin.")},
		{"SignatureDoesNotMatch|InvalidAccessKeyId|InvalidAccessKey|The Access Key Id|The request signature", core.T("The access key or the secret key is wrong.", "Erişim anahtarı ya da gizli anahtar yanlış.")},
		{"NoSuchBucket|bucket does not exist|specified bucket", core.T("There is no such bucket.", "Böyle bir kova yok.")},
		{"unable to authenticate|401 Unauthorized", core.T("The user name or the password is wrong.", "Kullanıcı adı ya da parola yanlış.")},
		{"host key is not the one", core.T("The server at this address is not the one it was before. If you changed it, take the place out and add it again.", "Bu adresteki sunucu önceki sunucu değil. Değiştirdiyseniz yeri çıkarıp yeniden ekleyin.")},
		{"Access Denied|AccessDenied|403 Forbidden|permission denied|Permission denied", core.T("The place does not allow writing there.", "Bu yer oraya yazmaya izin vermiyor.")},
		{"no space left|507 Insufficient|quota", core.T("There is no room left at this place.", "Bu yerde boş alan kalmadı.")},
		{"no such host|connection refused|i/o timeout|no route to host|network is unreachable|context deadline|connection reset|EOF", core.T("This place does not answer. Check the address.", "Bu yer yanıt vermiyor. Adresi kontrol edin.")},
	} {
		for word := range strings.SplitSeq(w.words, "|") {
			if strings.Contains(said, word) {
				return (&core.Error{Status: 502, Code: "place", Msg: w.msg}).With(err)
			}
		}
	}
	return &core.Error{Status: 502, Code: "place", Msg: core.Tf("The backup program stopped: %s", "Yedekleme programı durdu: %s", lastWords(said))}
}

// lastWords is the last thing restic said, without the JSON around it.
func lastWords(said string) string {
	l := said[strings.LastIndexByte(strings.TrimSpace(said), '\n')+1:]
	var x struct{ Message string }
	if json.Unmarshal([]byte(l), &x) == nil && x.Message != "" {
		l = x.Message
	}
	return l[:min(len(l), 300)]
}

var repoLocks sync.Map

// alone keeps two changes of one collection apart.
func (r Repo) alone() func() {
	p := r.Place
	m, _ := repoLocks.LoadOrStore(strings.Join([]string{p.Kind, p.Endpoint, p.Host, p.Bucket, p.Path, r.Name}, "|"), &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

// Snap is one backup.
type Snap struct {
	ID    string   `json:"id"`
	At    int64    `json:"at"`
	Tags  []string `json:"tags"`
	Size  int64    `json:"size"`  // what it holds
	Added int64    `json:"added"` // what had to travel
}

func (r Repo) list(ctx context.Context) ([]Snap, error) {
	var b bytes.Buffer
	if err := r.do(ctx, false, job{out: &b, most: 10 * time.Minute}, "snapshots", "--no-lock"); err != nil {
		if errors.Is(err, core.ErrNotFound) || core.AsError(err).Code == core.ErrNotFound.Code {
			return []Snap{}, nil
		}
		return nil, err
	}
	var all []struct {
		ID      string
		Time    time.Time
		Tags    []string
		Summary struct {
			Total int64 `json:"total_bytes_processed"`
			Added int64 `json:"data_added_packed"`
		}
	}
	if err := json.Unmarshal(b.Bytes(), &all); err != nil {
		return nil, err
	}
	out := []Snap{}
	for _, s := range all {
		out = append(out, Snap{ID: s.ID, At: s.Time.Unix(), Tags: s.Tags, Size: s.Summary.Total, Added: s.Summary.Added})
	}
	slices.SortFunc(out, func(a, b Snap) int { return int(b.At - a.At) })
	return out, nil
}

// thin keeps the newest backups with a tag and gives back the room of the others.
func (r Repo) thin(ctx context.Context, tag string, keep int) error {
	if keep <= 0 {
		return nil
	}
	return r.do(ctx, false, job{out: io.Discard}, "forget", "--tag", tag, "--group-by", "host", "--keep-last", fmt.Sprint(keep), "--prune", "--max-unused", "10%")
}

func (r Repo) forget(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if !reSnap.MatchString(id) {
			return core.ErrNotFound
		}
	}
	return r.do(ctx, false, job{out: io.Discard}, append([]string{"forget", "--prune"}, ids...)...)
}

// erase takes a whole collection away. At other places a small file with its key stays, which holds nothing.
func (r Repo) erase(ctx context.Context) error {
	if err := r.check(); err != nil {
		return err
	}
	if r.Place.Kind == "local" {
		if err := r.mounted(); err != nil {
			return err
		}
		return os.RemoveAll(r.folder())
	}
	all, err := r.list(ctx)
	if err != nil || len(all) == 0 {
		return err
	}
	ids := []string{}
	for _, s := range all {
		ids = append(ids, s.ID)
	}
	return r.forget(ctx, ids)
}

// Entry is a file or a folder in a backup.
type Entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	At   int64  `json:"at"`
}

// look lists one folder of a backup. For a file it returns only that file and dir is false.
func (r Repo) look(ctx context.Context, snap, at string) (all []Entry, dir bool, err error) {
	if !reSnap.MatchString(snap) {
		return nil, false, core.ErrNotFound
	}
	at = path.Clean("/" + at)
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(r.do(ctx, false, job{out: pw, most: 10 * time.Minute}, "ls", "--no-lock", snap, at))
	}()
	defer pr.Close()
	all = []Entry{}
	for d := json.NewDecoder(pr); ; {
		var n struct {
			Name, Type, Path string
			Size             int64
			Mtime            time.Time
			Kind             string `json:"struct_type"`
		}
		if err := d.Decode(&n); err == io.EOF {
			return all, dir, nil
		} else if err != nil {
			return nil, false, err
		}
		switch {
		case n.Kind != "node" || n.Type != "dir" && n.Type != "file" && n.Type != "symlink":
		case n.Path == at && n.Type == "dir":
			dir = true
		case n.Path == at:
			all = append(all, Entry{Name: n.Name, Size: n.Size, At: n.Mtime.Unix()})
		case path.Dir(n.Path) == at && len(all) < 10_000:
			all = append(all, Entry{Name: n.Name, Dir: n.Type == "dir", Size: n.Size, At: n.Mtime.Unix()})
		}
	}
}
