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
	"net"
	"net/netip"
	"net/url"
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
	Kind     string `json:"kind"`               // local, s3, sftp, webdav, azure or google
	Path     string `json:"path,omitempty"`     // a folder there
	Endpoint string `json:"endpoint,omitempty"` // the address of S3 and WebDAV
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket,omitempty"` // for Azure the container
	Host     string `json:"host,omitempty"`   // of SFTP, with the port
	User     string `json:"user,omitempty"`   // for S3 the access key, for Azure the storage account
	Password string `json:"password,omitempty"`
	Key      string `json:"key,omitempty"`      // a private SSH key instead of a password, for Google the key file
	HostKey  string `json:"host_key,omitempty"` // the SFTP server has to show this one
	Guard    bool   `json:"guard,omitempty"`    // a customer typed the address: nothing inside may be reached
	Quiet    bool   `json:"quiet,omitempty"`    // who reads the errors must not learn where this is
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
	reAzure  = regexp.MustCompile(`^[a-z0-9]{3,24}$`)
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
	if p.Guard {
		defer func() {
			if err == nil {
				err = p.outside()
			}
		}()
	}
	switch p.Kind {
	case "local":
		if p.Guard {
			return core.ErrDenied
		}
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
	case "azure":
		if !reAzure.MatchString(p.User) || p.Password == "" {
			return core.Bad("user", core.T("Azure needs the name of the storage account and one of its keys.", "Azure için depolama hesabının adı ve anahtarlarından biri gerekir."))
		}
		if !reBucket.MatchString(p.Bucket) {
			return core.Bad("bucket", core.T("Write the name of the container.", "Konteynerin adını yazın."))
		}
		return nil
	case "google":
		if !reBucket.MatchString(p.Bucket) {
			return core.Bad("bucket", core.T("Write the name of the bucket.", "Kovanın adını yazın."))
		}
		_, err := googleKey(p.Key)
		return err
	}
	return core.Bad("kind", core.T("Choose a kind of place.", "Bir yer türü seçin."))
}

var errInside = core.Bad("endpoint", core.T("This address lies inside the server or its network. Only places on the open internet can be used.", "Bu adres sunucunun ya da ağının içinde. Yalnızca internetteki yerler kullanılabilir."))

var errSilent = &core.Error{Status: 502, Code: "place", Msg: core.T("This place did not answer in time. Check the address.", "Bu yer zamanında yanıt vermedi. Adresi kontrol edin.")}

// outside refuses at once what can be seen without asking anybody. bridge.Door does the real check.
func (p *Place) outside() error {
	if (p.Kind == "s3" || p.Kind == "webdav") && !strings.HasPrefix(p.Endpoint, "https://") {
		return core.Bad("endpoint", core.T("The address has to begin with https://, so that nobody can read along.", "Adres https:// ile başlamalı; böylece kimse araya giremez."))
	}
	host := p.host()
	if a, err := netip.ParseAddr(host); err == nil && !bridge.Outside(a) || strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return errInside
	}
	return nil
}

// host is the server somebody typed; Azure and Google have only their own.
func (p *Place) host() (host string) {
	switch p.Kind {
	case "s3", "webdav":
		if u, err := url.Parse(p.Endpoint); err == nil {
			host = u.Hostname()
		}
	case "sftp":
		host, _, _ = net.SplitHostPort(p.Host)
	}
	return host
}

// look asks for the address of a name before anything starts.
func (p *Place) look(ctx context.Context) error {
	host := p.host()
	if host == "" {
		return nil
	}
	err := bridge.Reachable(ctx, host)
	if errors.Is(err, bridge.ErrInside) {
		return errInside
	}
	if err != nil {
		return (&core.Error{Status: 502, Code: "place", Msg: core.T("There is no server with this name.", "Bu adda bir sunucu yok.")}).With(err)
	}
	return nil
}

// googleKey takes only what a service account needs out of a key file. The other kinds of such files can name programs
// to run and addresses to ask.
func googleKey(raw string) (string, error) {
	var k struct {
		Type    string `json:"type"`
		Project string `json:"project_id"`
		ID      string `json:"private_key_id"`
		Key     string `json:"private_key"`
		Email   string `json:"client_email"`
		Token   string `json:"token_uri"`
	}
	if len(raw) > 20_000 || json.Unmarshal([]byte(raw), &k) != nil || k.Type != "service_account" || k.Key == "" || k.Email == "" {
		return "", core.Bad("key", core.T("Paste the whole key file of a service account. It is a text that begins with {.", "Bir hizmet hesabının anahtar dosyasını bütünüyle yapıştırın. { ile başlayan bir metindir."))
	}
	k.Token = "https://oauth2.googleapis.com/token"
	b, err := json.Marshal(k)
	return string(b), err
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
		if r.Place.Quiet {
			return core.Conflict(core.T("This place is not ready at the moment.", "Bu yer şu anda hazır değil."))
		}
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
	tries  int // give up after so many answers that failed; 0 waits as long as restic does, which is 15 minutes
}

const (
	hurry = 2 // somebody sits in front of the page and waits
	soon  = 3
)

const cacheDir = "/var/cache/" + brand.Bin + "/restic"

func (r Repo) once(ctx context.Context, j job, args ...string) error {
	word := core.Secret(8)
	file := brand.Run + "/vault/" + word
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	env := map[string]string{"RESTIC_PASSWORD": r.Secret, "RESTIC_CACHE_DIR": "/cache", "RESTIC_PROGRESS_FPS": "0.5", "TMPDIR": "/tmp", "HOME": "/tmp", "GOMAXPROCS": "2"}
	see := append([]string{resticBin(), "-/etc/resolv.conf", "-/etc/hosts", "-/etc/nsswitch.conf", "/etc/ssl/certs"}, j.see...)
	change := slices.Clone(j.change)
	p := r.Place
	var self string
	var err error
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
	case "azure":
		env["RESTIC_REPOSITORY"] = "azure:" + p.Bucket + ":/" + path.Join(p.Path, r.Name)
		env["AZURE_ACCOUNT_NAME"], env["AZURE_ACCOUNT_KEY"] = p.User, p.Password
	case "google":
		key, err := googleKey(p.Key)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file+".key", []byte(key), 0o600); err != nil {
			return err
		}
		defer os.Remove(file + ".key")
		see = append(see, file+".key:/key")
		env["RESTIC_REPOSITORY"] = "gs:" + p.Bucket + ":/" + path.Join(p.Path, r.Name)
		env["GOOGLE_APPLICATION_CREDENTIALS"] = "/key"
	}
	if p.Kind != "local" {
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			return err
		}
		change = append(change, cacheDir+":/cache")
		if self, err = os.Executable(); err != nil {
			return err
		}
		see = append(see, self+":/bridge", self)
	}
	program, extra := []string{resticBin()}, []string(nil)
	var door *bridge.Door
	if p.Guard {
		var closed context.CancelFunc
		ctx, closed = context.WithCancel(ctx)
		defer closed()
		if door, err = bridge.OpenDoor(ctx, file+".door", closed); err != nil {
			return err
		}
		defer door.Close()
		change = append(change, file+".door:/door")
		env["BRIDGE_DOOR"] = "/door"
		// systemd-run wants to see the program out here too, so it has the same name in both places.
		program = append([]string{self, "bridge", "room"}, program...)
		// Whoever owns the place can also make it answer with nonsense, for ever or without an end.
		most := readerMemory(memInfo()["MemTotal"])
		extra = []string{"PrivateNetwork=yes", "RestrictAddressFamilies=AF_NETLINK", fmt.Sprintf("MemoryMax=%d", most), "MemorySwapMax=0"}
		env["GOMEMLIMIT"] = fmt.Sprint(most / 5 * 4)
	}
	// Everybody can ask systemd for the variables of a unit, but not read this file.
	var lines strings.Builder
	for _, k := range sortedKeys(env) {
		lines.WriteString(k + "=" + quote(env[k]) + "\n")
	}
	if err := os.WriteFile(file, []byte(lines.String()), 0o600); err != nil {
		return err
	}
	defer os.Remove(file)
	unit := brand.Bin + "-vault-" + word + ".service"
	run := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + unit}
	if j.most == 0 {
		j.most = 24 * time.Hour
		if p.Guard {
			j.most = 6 * time.Hour
		}
	}
	who := "CapabilityBoundingSet=CAP_DAC_READ_SEARCH"
	if j.uid != "" {
		run = append(run, "--uid="+j.uid, "--gid="+j.uid, "-p", "AmbientCapabilities=CAP_DAC_READ_SEARCH")
	}
	for _, x := range append([]string{who, "EnvironmentFile=" + file, "TemporaryFileSystem=/", "BindReadOnlyPaths=" + strings.Join(see, " "), "BindPaths=" + strings.Join(change, " "),
		fmt.Sprintf("RuntimeMaxSec=%d", int(j.most.Seconds())), firstToGo, "Nice=10", "CPUWeight=30", "IOWeight=30", "IOSchedulingClass=idle"}, append(slices.Clone(lockedDown), extra...)...) {
		if x != "BindPaths=" {
			run = append(run, "-p", x)
		}
	}
	begin := time.Now()
	work, giveUp := context.WithCancel(ctx)
	defer giveUp()
	w := watch{log: j.log, stop: giveUp, tries: j.tries}
	err = cmd{name: "systemd-run", args: append(append(append(run, program...), "--json"), args...), in: j.in, out: j.out, log: w.line}.run(work)
	switch {
	case w.said == "":
	case w.over && ctx.Err() == nil:
		err = &toolError{name: "restic", err: errHopeless, said: w.said}
	case errors.Is(ctx.Err(), context.DeadlineExceeded): // the time is up; say what it was waiting for
		err = &toolError{name: "restic", err: ctx.Err(), said: w.said}
	}
	defer func() { r.clean(err) }()
	if work.Err() != nil { // the unit does not belong to systemd-run and would go on
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = systemctl(stop, "stop", unit)
	}
	switch {
	case door != nil && door.Refused():
		return errInside
	case err != nil && ctx.Err() == nil && p.Kind != "local" && time.Since(begin) >= j.most:
		return errSilent
	}
	return err
}

var (
	errHopeless = errors.New("the place does not work")
	reHopeless  = regexp.MustCompile(`request signature we calculated|SignatureDoesNotMatch|InvalidAccessKeyId|Access Key Id you provided|AuthenticationFailed|invalid_grant|invalid_client|[Ss]pecified bucket does not exist|NoSuchBucket|Access ?Denied|x509: |30[1278] (?:Moved|Found|Temporary|Permanent)`)
)

// watch reads along. restic tries everything again for a quarter of an hour, also what will never work: a wrong key stays
// wrong. The third answer of that kind ends it, and any answer when there are only so many tries.
type watch struct {
	log   func(string)
	stop  func()
	tries int
	all   int    // how many tries failed
	seen  int    // how often the answer was one that stays
	said  string // the last answer to a try that failed
	over  bool
}

func (w *watch) line(s string) {
	if w.log != nil {
		w.log(s)
	}
	if !strings.Contains(s, "retrying after") || w.over {
		return
	}
	w.said = s
	w.all++
	if reHopeless.MatchString(s) {
		w.seen++
	}
	if w.over = w.seen == 3 || w.all == w.tries; w.over {
		w.stop()
	}
}

// clean takes the keys out of what a program said, before anybody reads it or writes it down.
func (r Repo) clean(err error) {
	var te *toolError
	if errors.As(err, &te) {
		for _, w := range []string{r.Secret, r.Place.Password, r.Place.Key, r.Place.User} {
			if len(w) > 3 {
				te.said = strings.ReplaceAll(te.said, w, "…")
			}
		}
	}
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
	if r.Place.Guard {
		if err := r.Place.look(ctx); err != nil {
			return err
		}
	}
	if first && j.in != nil {
		// What comes from a stream can only be read once, so the collection has to be there before.
		if err := r.knock(ctx); err != nil {
			return err
		}
	}
	err := r.once(ctx, j, args...)
	switch exitCode(err) {
	case resticNoRepo:
		if !first {
			return core.ErrNotFound.With(err)
		}
		if err = r.once(ctx, job{out: io.Discard, most: 10 * time.Minute, tries: j.tries}, "init"); err == nil {
			err = r.once(ctx, j, args...)
		}
	case resticLocked:
		if err = r.once(ctx, job{out: io.Discard, most: 10 * time.Minute}, "unlock", "--remove-all"); err == nil {
			err = r.once(ctx, j, args...)
		}
	}
	return r.Place.explain(err)
}

// knock makes sure that a place answers and has a collection. With a backup itself restic would go on trying for a
// quarter of an hour before it says so.
func (r Repo) knock(ctx context.Context) error {
	return r.do(ctx, true, job{out: io.Discard, most: 3 * time.Minute, tries: soon}, "cat", "config")
}

// explain says in plain words why a place did not do what it should. What the place itself answered is shown only to the
// administrators: a customer could learn something about the inside of a server or about somebody else's place from it.
func (p *Place) explain(err error) error {
	var te *toolError
	if !errors.As(err, &te) {
		return err
	}
	said := te.said
	for _, w := range []struct {
		words string
		msg   core.Text
	}{
		{bridge.ErrInside.Error(), errInside.Msg},
		{bridge.ErrNoRoom.Error(), core.T("This server cannot keep such a place apart from its own network. Ask whoever looks after it.", "Bu sunucu böyle bir yeri kendi ağından ayıramıyor. Sunucuya bakan kişiye sorun.")},
		{"wrong password or no key found", core.T("There are backups at this place that this panel cannot open. Choose another folder.", "Bu yerde bu panelin açamadığı yedekler var. Başka bir klasör seçin.")},
		{"SignatureDoesNotMatch|InvalidAccessKeyId|InvalidAccessKey|The Access Key Id|The request signature|AuthenticationFailed|invalid_grant|invalid_client", core.T("The access key or the secret key is wrong.", "Erişim anahtarı ya da gizli anahtar yanlış.")},
		{"NoSuchBucket|bucket does not exist|specified bucket|ContainerNotFound", core.T("There is no such bucket.", "Böyle bir kova yok.")},
		{"unable to authenticate|401 Unauthorized", core.T("The user name or the password is wrong.", "Kullanıcı adı ya da parola yanlış.")},
		{"host key is not the one", core.T("The server at this address is not the one it was before. If you changed it, take the place out and add it again.", "Bu adresteki sunucu önceki sunucu değil. Değiştirdiyseniz yeri çıkarıp yeniden ekleyin.")},
		{"301 Moved|302 Found|307 Temporary|308 Permanent", core.T("This address leads on to another one. Enter the one it leads to.", "Bu adres başka bir adrese yönlendiriyor. Yönlendirdiği adresi yazın.")},
		{"x509: ", core.T("The certificate of this place is not valid for this address. Use the name its owner gives you.", "Bu yerin sertifikası bu adres için geçerli değil. Sahibinin verdiği adı kullanın.")},
		{"Access Denied|AccessDenied|403 Forbidden|permission denied|Permission denied", core.T("The place does not allow writing there.", "Bu yer oraya yazmaya izin vermiyor.")},
		{"no space left|507 Insufficient|quota", core.T("There is no room left at this place.", "Bu yerde boş alan kalmadı.")},
		{"no such host|connection refused|i/o timeout|no route to host|network is unreachable|context deadline|connection reset|unexpected HTTP response (502)|EOF", core.T("This place does not answer. Check the address.", "Bu yer yanıt vermiyor. Adresi kontrol edin.")},
	} {
		for word := range strings.SplitSeq(w.words, "|") {
			if strings.Contains(said, word) {
				return (&core.Error{Status: 502, Code: "place", Msg: w.msg}).With(err)
			}
		}
	}
	if p.Guard || p.Quiet {
		return (&core.Error{Status: 502, Code: "place", Msg: core.T("This place does not do what it should. Check its address, name and keys.", "Bu yer beklendiği gibi çalışmıyor. Adresini, adını ve anahtarlarını kontrol edin.")}).With(err)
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
	if err := r.do(ctx, false, job{out: &b, most: 10 * time.Minute, tries: soon}, "snapshots", "--no-lock"); err != nil {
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
	Link bool   `json:"link,omitempty"`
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
		pw.CloseWithError(r.do(ctx, false, job{out: pw, most: 10 * time.Minute, tries: soon}, "ls", "--no-lock", snap, at))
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
			all = append(all, Entry{Name: n.Name, Dir: n.Type == "dir", Link: n.Type == "symlink", Size: n.Size, At: n.Mtime.Unix()})
		}
	}
}
