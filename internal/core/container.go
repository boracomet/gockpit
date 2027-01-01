package core

import (
	"encoding/json"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// KindContainer is a site whose program comes as a ready image, as for Docker.
const KindContainer Kind = "container"

func init() { Kinds = append(Kinds, KindContainer) }

// Container is the image a site runs and what it gets from the site. The port on this server, the variables and an own
// start command stand in App, as for every other program.
type Container struct {
	Image  string `json:"image,omitempty"`  // always with its registry, as in docker.io/library/nginx:1.29
	Inside int    `json:"inside,omitempty"` // the port the program listens on inside; 0: the one the image names
	Mounts Mounts `json:"mounts,omitempty"`
	Beside []Side `json:"beside,omitempty"`
	Name   string `json:"name,omitempty"` // what those beside it call this one; "site" works always
	Data   bool   `json:"data,omitempty"` // it reaches MariaDB and PostgreSQL over their sockets

	User     string `json:"user,omitempty"`     // for an image not everybody may fetch
	Password string `json:"password,omitempty"` // only on its way: from the form to the panel, and from the panel to the engine
}

// Side is a further container of a site, such as its own database. All of them share one network: each finds the others
// under their names, and nobody outside of the site reaches any but the first.
type Side struct {
	Name   string            `json:"name"`
	Image  string            `json:"image"`
	Mounts Mounts            `json:"mounts,omitempty"`
	Env    map[string]string `json:"env,omitempty"`
	Start  string            `json:"start,omitempty"`
}

// MostSides is how many containers can stand beside the first one.
const MostSides = 5

var reSide = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,30}$`)

func (x *Side) clean() (err error) {
	if !reSide.MatchString(x.Name) || x.Name == "site" || x.Name == "localhost" {
		return Bad("beside", Tf("%q cannot be the name of a container. Use small letters and digits, such as db.", "%q bir kapsayıcı adı olamaz. db gibi küçük harf ve rakam kullanın.", x.Name))
	}
	if x.Image, err = ImageName("beside", x.Image); err != nil {
		return err
	}
	if err = x.Mounts.clean("beside"); err != nil {
		return err
	}
	if x.Start, err = Line("beside", x.Start, 1000); err != nil {
		return err
	}
	if _, err = Words("beside", x.Start); err != nil {
		return err
	}
	return cleanEnv(x.Env)
}

// Mounts can also be written as text, see ParseMounts.
type Mounts []Mount

func (m *Mounts) UnmarshalText(b []byte) (err error) {
	*m, err = ParseMounts(string(b))
	return err
}

func (m *Mounts) UnmarshalJSON(b []byte) error {
	var text string
	var lines []string
	if json.Unmarshal(b, &text) == nil || json.Unmarshal(b, &lines) == nil {
		return m.UnmarshalText([]byte(strings.Join(append(lines, text), "\n")))
	}
	return json.Unmarshal(b, (*[]Mount)(m))
}

func (m Mounts) String() string {
	out := []string{}
	for _, x := range m {
		out = append(out, x.String())
	}
	return strings.Join(out, "\n")
}

// Mount shows a folder of the site to the container.
type Mount struct {
	Folder string `json:"folder"` // below the folder of the site
	Path   string `json:"path"`   // inside
	Read   bool   `json:"read,omitempty"`
}

func (m Mount) String() string {
	if m.Read {
		return m.Folder + ":" + m.Path + ":ro"
	}
	return m.Folder + ":" + m.Path
}

// Running is the version of an image a site runs.
type Running struct {
	Name   string   `json:"name,omitempty"` // of one beside the first
	Image  string   `json:"image"`
	Digest string   `json:"digest"`           // which version exactly
	At     int64    `json:"at"`               // when it was fetched
	Before string   `json:"before,omitempty"` // the version it can go back to
	Inside int      `json:"inside"`           // the port that is used inside
	Lost   []string `json:"lost,omitempty"`   // folders the image wants to keep and that no folder of the site stands behind
	Size   int64    `json:"size"`

	Beside []Running `json:"beside,omitempty"`
}

// Short is a digest as people can compare it.
func Short(digest string) string {
	_, d, _ := strings.Cut(digest, ":")
	return d[:min(12, len(d))]
}

var (
	reImagePath = regexp.MustCompile(`^[a-z0-9]+((\.|_{1,2}|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_{1,2}|-+)[a-z0-9]+)*)*$`)
	reImageTag  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	reDigest    = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	reRegistry  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?$`)
	reInside    = regexp.MustCompile(`^(/[A-Za-z0-9._@+-]+)+$`)
)

// ImageName brings the name of an image into its full form: registry, path and tag. It takes what people copy from the
// pages of Docker Hub too.
func ImageName(field, s string) (string, error) {
	bad := Bad(field, T("Write the name of an image, such as nginx:1.29 or ghcr.io/owner/app.", "nginx:1.29 ya da ghcr.io/sahibi/uygulama gibi bir imaj adı yazın."))
	s = strings.TrimSpace(s)
	for _, p := range []string{"docker pull ", "podman pull ", "docker://", "https://", "http://"} {
		s = strings.TrimSpace(strings.TrimPrefix(s, p))
	}
	if s == "" || len(s) > 500 {
		return "", bad
	}
	if p, ok := strings.CutPrefix(s, "hub.docker.com/"); ok {
		p, _, _ = strings.Cut(p, "?")
		p = strings.TrimSuffix(strings.TrimSuffix(p, "/"), "/tags")
		if n, ok := strings.CutPrefix(p, "_/"); ok {
			s = "library/" + n
		} else if s, ok = strings.CutPrefix(p, "r/"); !ok {
			return "", bad
		}
	}
	name, digest, pinned := strings.Cut(s, "@")
	if pinned && !reDigest.MatchString(digest) {
		return "", Bad(field, T("After the @ comes the exact version, as in @sha256:… with 64 digits.", "@ işaretinden sonra tam sürüm gelir: @sha256:… ve 64 hane."))
	}
	tag := "latest"
	if i := strings.LastIndexByte(name, ':'); i > strings.LastIndexByte(name, '/') {
		name, tag = name[:i], name[i+1:]
	}
	if !reImageTag.MatchString(tag) {
		return "", bad
	}
	host, rest, ok := strings.Cut(name, "/")
	if !ok || !strings.ContainsAny(host, ".:") && host != "localhost" { // no registry in front
		host, rest = "docker.io", name
	}
	host = strings.ToLower(host)
	if slices.Contains([]string{"index.docker.io", "registry-1.docker.io", "registry.hub.docker.com"}, host) {
		host = "docker.io"
	}
	if !reRegistry.MatchString(host) {
		return "", Bad(field, Tf("%q cannot be the name of a registry. It looks like ghcr.io or registry.example.com.", "%q bir kayıt sunucusu adı olamaz. ghcr.io ya da registry.example.com gibi görünür.", host))
	}
	bare, port, _ := strings.Cut(host, ":")
	if _, err := netip.ParseAddr(bare); err == nil {
		return "", Bad(field, T("Write the registry with its name, not with an IP address.", "Kayıt sunucusunu IP adresiyle değil, adıyla yazın."))
	}
	if n, _ := strconv.Atoi(port); port != "" && (n < 1 || n > 65535) {
		return "", bad
	}
	if host == "docker.io" && !strings.Contains(rest, "/") {
		rest = "library/" + rest
	}
	if len(rest) > 255 || !reImagePath.MatchString(rest) {
		if strings.ToLower(rest) != rest {
			return "", Bad(field, T("Names of images have only small letters.", "İmaj adlarında yalnızca küçük harf olur."))
		}
		return "", bad
	}
	if pinned {
		return host + "/" + rest + "@" + digest, nil
	}
	return host + "/" + rest + ":" + tag, nil
}

// ImageAt names one version of an image for good: a tag can lead to another one tomorrow, a digest cannot.
func ImageAt(image, digest string) (string, error) {
	image, err := ImageName("image", image)
	if err != nil {
		return "", err
	}
	if !reDigest.MatchString(digest) {
		return "", Bad("image", T("This is no version of an image.", "Bu bir imaj sürümü değil."))
	}
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndexByte(image, ':'); i > strings.LastIndexByte(image, '/') {
		image = image[:i]
	}
	return image + "@" + digest, nil
}

// Title is the image as people call it.
func (c Container) Title() string {
	return strings.TrimPrefix(strings.TrimPrefix(c.Image, "docker.io/library/"), "docker.io/")
}

// Registry is the server an image comes from.
func (c Container) Registry() string {
	host, _, _ := strings.Cut(c.Image, "/")
	return host
}

// Login is what a registry wants to see before it hands out a private image, in the form podman reads.
func (c Container) Login() ([]byte, error) {
	if c.User == "" || c.Password == "" {
		return nil, nil
	}
	type entry struct {
		Auth []byte `json:"auth"` // written as base64
	}
	return json.Marshal(map[string]any{"auths": map[string]entry{c.Registry(): {[]byte(c.User + ":" + c.Password)}}})
}

// ParseMounts reads one folder a line: data:/var/lib/data, or data:/var/lib/data:ro when the container may only read it.
func ParseMounts(s string) (out Mounts, err error) {
	for _, l := range Lines(s) {
		folder, to, ok := strings.Cut(l, ":")
		to, only, more := strings.Cut(to, ":")
		only = strings.TrimSpace(only)
		if !ok || more && only != "ro" && only != "rw" {
			return nil, Bad("mounts", Tf("%q must look like data:/var/lib/data. The first is a folder of the site, the second its place in the container.", "%q, veri:/var/lib/data gibi olmalı. Birincisi sitenin bir klasörü, ikincisi kapsayıcının içindeki yeri.", l))
		}
		out = append(out, Mount{Folder: strings.TrimSpace(folder), Path: strings.TrimSpace(to), Read: only == "ro"})
	}
	return out, nil
}

func (all Mounts) clean(field string) (err error) {
	if len(all) > 30 {
		return Bad(field, T("A container can get at most 30 folders.", "Bir kapsayıcı en fazla 30 klasör alabilir."))
	}
	seen := []string{}
	for i, m := range all {
		if slices.Contains(strings.Split(m.Folder, "/"), "..") {
			return Bad(field, Tf("%s leads out of the site. Only its own folders can be given.", "%s sitenin dışına çıkıyor. Yalnızca sitenin kendi klasörleri verilebilir.", m.Folder))
		}
		if m.Folder, err = PlainPath(field, m.Folder); err != nil {
			return err
		}
		if m.Folder == "." || slices.ContainsFunc(strings.Split(m.Folder, "/"), func(p string) bool { return strings.HasPrefix(p, ".") }) {
			return Bad(field, T("Give the container single folders of the site, such as data. The whole site and hidden folders stay outside.", "Kapsayıcıya sitenin tek tek klasörlerini verin, veri gibi. Sitenin tamamı ve gizli klasörler dışarıda kalır."))
		}
		to := path.Clean(m.Path)
		if !reInside.MatchString(to) || len(to) > 500 || slices.ContainsFunc([]string{"/proc", "/sys", "/dev", "/run/secrets"}, func(p string) bool { return to == p || strings.HasPrefix(to, p+"/") }) {
			return Bad(field, Tf("%q cannot be a place inside the container. It starts with /, as in /var/lib/data.", "%q kapsayıcının içinde bir yer olamaz. /var/lib/data gibi / ile başlar.", m.Path))
		}
		if slices.Contains(seen, to) {
			return Bad(field, Tf("Two folders cannot both be %s.", "İki klasör birden %s olamaz.", to))
		}
		seen = append(seen, to)
		m.Path = to
		all[i] = m
	}
	return nil
}

func (c *Container) clean() (err error) {
	if c.Image, err = ImageName("image", c.Image); err != nil {
		return err
	}
	if c.Inside < 0 || c.Inside > 65535 {
		return Bad("inside", T("Use a port from 1 to 65535.", "1 ile 65535 arasında bir port kullanın."))
	}
	if err := c.Mounts.clean("mounts"); err != nil {
		return err
	}
	if len(c.Beside) > MostSides {
		return Bad("beside", Tf("At most %d containers can stand beside the first one.", "İlk kapsayıcının yanında en fazla %d tane daha olabilir.", MostSides))
	}
	if len(c.Beside) == 0 {
		c.Name = ""
	}
	if c.Name != "" && !reSide.MatchString(c.Name) {
		return Bad("beside", Tf("%q cannot be the name of a container. Use small letters and digits, such as db.", "%q bir kapsayıcı adı olamaz. db gibi küçük harf ve rakam kullanın.", c.Name))
	}
	names := []string{c.Name}
	for i := range c.Beside {
		if err := c.Beside[i].clean(); err != nil {
			return err
		}
		if slices.Contains(names, c.Beside[i].Name) {
			return Bad("beside", Tf("Two containers cannot both be called %s.", "İki kapsayıcının adı birden %s olamaz.", c.Beside[i].Name))
		}
		names = append(names, c.Beside[i].Name)
	}
	if c.User, err = Line("registry_user", c.User, 200); err != nil {
		return err
	}
	if strings.Contains(c.User, ":") {
		return Bad("registry_user", T("The name cannot have a colon.", "Ad iki nokta içeremez."))
	}
	if len(c.Password) > 10_000 || strings.ContainsAny(c.Password, "\x00\r\n") { // some registries give out very long ones
		return Bad("registry_password", T("This password cannot be used.", "Bu parola kullanılamaz."))
	}
	if c.User == "" {
		c.Password = ""
	}
	return nil
}

// Words cuts a command into its words, as a shell does with quotes and backslashes. Nothing else of a shell works here.
func Words(field, s string) (out []string, err error) {
	var b strings.Builder
	quote, open := rune(0), false
	esc := false
	for _, r := range s {
		switch {
		case esc:
			b.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'':
			esc, open = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			b.WriteRune(r)
		case r == '"' || r == '\'':
			quote, open = r, true
		case r == ' ' || r == '\t':
			if open {
				out = append(out, b.String())
				b.Reset()
				open = false
			}
		default:
			b.WriteRune(r)
			open = true
		}
	}
	if quote != 0 || esc {
		return nil, Bad(field, T("A quotation mark in this command is not closed.", "Bu komutta kapanmamış bir tırnak var."))
	}
	if open {
		out = append(out, b.String())
	}
	return out, nil
}
