package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/crate"
)

// Sites with a container. Podman runs an image as the customer and stays away afterwards: what keeps running is the
// container itself, conmon (which writes its log) and slirp4netns (its way to the internet), all in the group of the
// account, so that its limits hold. Everything podman keeps lies in the folder of the site.

const podman = "/usr/bin/podman"

func init() {
	packets = append(packets, packet{"podman", "other", "Podman", core.T("Runs ready-made images, as for Docker, each as its own customer and without a service in the background.", "Docker'daki gibi hazır imajları çalıştırır; her biri kendi müşterisi olarak, arka planda servis olmadan."),
		[]string{"podman", "crun", "slirp4netns"}, podman, func(_ *Engine, ctx context.Context, _ func(string)) error {
			// The packages bring a door for root and helpers that start with the server. Nothing here uses them.
			for _, u := range []string{"podman.socket", "podman.service", "podman-restart.service", "podman-auto-update.timer", "podman-auto-update.service", "podman-clean-transient.service"} {
				_ = systemctl(ctx, "disable", "--now", u)
			}
			return nil
		}})
}

// image is a fetched image.
type image struct {
	Name   string   `json:"name"` // as somebody asked for it
	ID     string   `json:"id"`
	Digest string   `json:"digest"`
	At     int64    `json:"at"`
	Ports  []int    `json:"ports,omitempty"`
	Keeps  []string `json:"keeps,omitempty"` // folders it wants to keep
	Stop   string   `json:"stop,omitempty"`  // the signal it wants to end with
	Size   int64    `json:"size"`
}

// images are the one a site runs and the one it ran before.
type images struct {
	Now    image `json:"now"`
	Before image `json:"before,omitzero"`

	Beside map[string]image `json:"beside,omitempty"` // by the names of the containers
}

// uses tells whether an image is needed.
func (all images) uses(id string) bool {
	for _, i := range all.Beside {
		if i.ID == id {
			return true
		}
	}
	return all.Now.ID == id || all.Before.ID == id
}

// same tells whether the same versions run.
func (all images) same(other images) bool {
	return all.Now.ID == other.Now.ID && maps.EqualFunc(all.Beside, other.Beside, func(a, b image) bool { return a.ID == b.ID })
}

func imagesFile(id int64) string { return siteEtc(id) + "/images.json" }

func imagesOf(id int64) (all images) {
	b, err := os.ReadFile(imagesFile(id))
	if err != nil || json.Unmarshal(b, &all) != nil {
		return images{}
	}
	return all
}

func (all images) save(id int64) error {
	b, err := json.Marshal(all)
	if err == nil {
		_, err = write(imagesFile(id), string(b), 0o600)
	}
	return err
}

// inside is the port a container is asked at.
func (i image) inside(c core.Container) int {
	if c.Inside != 0 {
		return c.Inside
	}
	for _, p := range []int{80, 8080, 3000, 8000} {
		if slices.Contains(i.Ports, p) {
			return p
		}
	}
	if len(i.Ports) > 0 {
		return i.Ports[0]
	}
	return 0
}

// lost are folders the image wants to keep while no folder of the site stands behind them.
func (i image) lost(c core.Container) (out []string) {
	for _, k := range i.Keeps {
		if !slices.ContainsFunc(c.Mounts, func(m core.Mount) bool { return m.Path == k || strings.HasPrefix(k, m.Path+"/") }) {
			out = append(out, k)
		}
	}
	return out
}

func running(s *core.Site) *core.Running {
	if s.Kind != core.KindContainer {
		return nil
	}
	all := imagesOf(s.ID)
	if all.Now.ID == "" {
		return nil
	}
	beside := []core.Running{}
	for _, x := range s.Container.Beside {
		if i, ok := all.Beside[x.Name]; ok {
			beside = append(beside, core.Running{Name: x.Name, Image: i.Name, Digest: i.Digest, At: i.At, Size: i.Size, Lost: i.lost(core.Container{Mounts: x.Mounts})})
		}
	}
	return &core.Running{Beside: beside, Image: all.Now.Name, Digest: all.Now.Digest, At: all.Now.At, Before: all.Before.Digest, Inside: all.Now.inside(s.Container), Lost: all.Now.lost(s.Container), Size: all.Now.Size}
}

// The numbers of the users inside

// Between the numbers systemd-nspawn takes and the end of what a program counts with a sign, nothing is given out by
// anybody (see "Users, Groups, UIDs and GIDs on systemd Systems"). Every account that needs them gets 65536 of its own.
const firstRange, lastRange, rangeSize = 1879048192, 2147352576, 1 << 16

var ranges sync.Mutex

type idRange struct {
	name        string
	from, count int
}

// readRanges reads /etc/subuid or /etc/subgid.
func readRanges(s string) (out []idRange) {
	for l := range strings.Lines(s) {
		f := strings.Split(strings.TrimSpace(l), ":")
		if len(f) != 3 {
			continue
		}
		from, err1 := strconv.Atoi(f[1])
		count, err2 := strconv.Atoi(f[2])
		if err1 == nil && err2 == nil {
			out = append(out, idRange{f[0], from, count})
		}
	}
	return out
}

// pickRange finds the range of an account, or the first free one.
func pickRange(account string, uids, gids []idRange) (from int, there bool, err error) {
	for _, r := range uids {
		if r.name == account && r.from >= firstRange && r.from < lastRange && r.count == rangeSize && slices.Contains(gids, r) {
			return r.from, true, nil
		}
	}
	taken := slices.Concat(uids, gids)
	for at := firstRange; at+rangeSize <= lastRange; at += rangeSize {
		if !slices.ContainsFunc(taken, func(r idRange) bool { return r.from < at+rangeSize && at < r.from+r.count }) {
			return at, false, nil
		}
	}
	return 0, false, core.Conflict(core.T("This server has no more room for accounts with containers.", "Bu sunucuda kapsayıcı kullanan yeni hesaplara yer kalmadı."))
}

// rangeOf gives an account its numbers. They are written where every other program looks before it hands some out, and
// userdel takes them away together with the account.
func rangeOf(ctx context.Context, account string) (int, error) {
	ranges.Lock()
	defer ranges.Unlock()
	files := [2][]idRange{}
	for i, f := range []string{"/etc/subuid", "/etc/subgid"} {
		b, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			err = os.WriteFile(f, nil, 0o644)
		}
		if err != nil {
			return 0, err
		}
		files[i] = readRanges(string(b))
	}
	from, there, err := pickRange(account, files[0], files[1])
	if err != nil || there {
		return from, err
	}
	r := fmt.Sprintf("%d-%d", from, from+rangeSize-1)
	return from, run(ctx, "usermod", "--add-subuids", r, "--add-subgids", r, account)
}

// The sandbox

// openSandbox is the sandbox of a site with as much of it opened as a container needs, and only for its own service. The
// container has walls of its own (podman: no rights over the system, a list of system calls, its own network, processes
// and files); these here stand around podman, conmon and slirp4netns. What is different from other sites, and why:
//
//   - It begins as root with CAP_SETUID, CAP_SETGID and CAP_SYS_ADMIN instead of as the customer without any. "gockpit
//     crate" needs them for some milliseconds to give the customer the users inside. Usually two programs with special
//     rights do that (newuidmap, newgidmap); then NoNewPrivileges would have to go for everything that runs here. Ubuntu
//     24.04 also refuses users of their own to programs without CAP_SYS_ADMIN, and this way nothing of that is weakened.
//     From then on everything runs as the customer, and no right it has reaches beyond its own list of users.
//   - RestrictNamespaces and PrivateUsers: a container is made of namespaces.
//   - RestrictSUIDSGID: the files of nearly every image have such rights. They mean nothing outside: the numbers are those
//     of the customer, and nobody else gets to these folders.
//   - ProtectKernelTunables, ProtectKernelLogs, ProtectHostname: they lay something over parts of /proc, and then the
//     kernel lets nobody mount a fresh one. Only the real root could write what they protect.
//   - SystemCallFilter: mounts, the name of the container, its own filter, and pidfd_getfd for the line at its door.
//   - AF_NETLINK, which other programs have too, sets up the network inside, and /dev/net/tun is that network. No other device is there.
func openSandbox(s *core.Site) []string {
	gone := []string{"User", "Group", "CapabilityBoundingSet", "RestrictNamespaces", "PrivateUsers", "RestrictSUIDSGID", "ProtectKernelTunables", "ProtectKernelLogs", "ProtectHostname", "SystemCallFilter", "RestrictAddressFamilies", "RemoveIPC"}
	out := slices.DeleteFunc(sandbox(s), func(l string) bool {
		name, _, _ := strings.Cut(l, "=")
		return slices.Contains(gone, name)
	})
	return append(out,
		"CapabilityBoundingSet=CAP_SETUID CAP_SETGID CAP_SYS_ADMIN",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK",
		"SystemCallFilter=@system-service @mount sethostname pidfd_getfd seccomp landlock_create_ruleset landlock_add_rule landlock_restrict_self",
		"BindPaths=/dev/net/tun", "DeviceAllow=/dev/net/tun rw",
		// Names are asked at the servers in this file. With one on this machine, slirp4netns would lead a container to all of
		// the ports there, and not only to that of the DNS.
		"BindReadOnlyPaths="+siteEtc(s.ID)+"/resolv.conf:/etc/resolv.conf",
	)
}

var resolvers = []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"}

// askNames makes the list of DNS servers for containers. One on this machine itself is left out, see openSandbox.
func askNames(files ...string) string {
	out := []string{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for l := range strings.Lines(string(b)) {
			w := strings.Fields(l)
			if len(w) < 2 || w[0] != "nameserver" {
				continue
			}
			if a, err := netip.ParseAddr(w[1]); err == nil && a.Zone() == "" && !a.Unmap().IsLoopback() && !a.IsUnspecified() && !slices.Contains(out, a.String()) {
				out = append(out, a.String())
			}
		}
		if len(out) > 0 {
			break
		}
	}
	if len(out) == 0 {
		out = []string{"9.9.9.9", "1.1.1.1"} // as Docker does it with two others
	}
	return "nameserver " + strings.Join(out[:min(len(out), 3)], "\nnameserver ") + "\n"
}

// Podman

// crateOf is the part that is the same for everything podman does for a site.
func crateOf(ctx context.Context, s *core.Site) (c crate.Crate, err error) {
	if c.UID, c.GID, err = idsOf(s.Account); err != nil {
		return c, err
	}
	if c.From, err = rangeOf(ctx, s.Account); err != nil {
		return c, err
	}
	run := siteRun(s.ID)
	c.Size, c.Folder = rangeSize, siteDir(s)
	c.Env = []string{
		"PATH=/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8", "HOME=" + siteDir(s) + "/.home", "TMPDIR=" + siteDir(s) + "/" + crate.Temp,
		"XDG_RUNTIME_DIR=" + run, "XDG_CONFIG_HOME=" + run + "/config",
		// Podman would ask for users of its own otherwise. It has them already.
		"_CONTAINERS_USERNS_CONFIGURED=done", "_CONTAINERS_ROOTLESS_UID=" + strconv.Itoa(c.UID), "_CONTAINERS_ROOTLESS_GID=" + strconv.Itoa(c.GID),
	}
	return c, nil
}

func podmanLine(s *core.Site, args ...string) []string {
	run := siteRun(s.ID)
	return append([]string{podman, "--log-level", "error", "--root", siteDir(s) + "/" + crate.Store, "--runroot", run + "/run", "--tmpdir", run + "/tmp",
		"--storage-driver", "overlay", "--cgroup-manager", "cgroupfs", "--events-backend", "none"}, args...)
}

// runLine starts the container. No value a customer can choose is ever read as an option: images begin with their
// registry, folders are named by number, places inside begin with "/" and hold no ":" or ",", and what follows the image
// is for the program in it.
func runLine(s *core.Site, i image) ([]string, error) {
	port := i.inside(s.Container)
	if port == 0 {
		return nil, core.Bad("inside", core.T("This image does not say at which port it answers. Write the port; it stands in the description of the image.", "Bu imaj hangi portta yanıt verdiğini söylemiyor. Portu siz yazın; imajın açıklamasında yazar."))
	}
	args := append(runArgs(s, "site"), "--network", slirp, "--publish", fmt.Sprintf("127.0.0.1:%d:%d/tcp", s.App.Port, port), "--env-file", crate.Shelf+"/env")
	args = append(args, volumes(s.Container.Mounts, 0)...)
	return finish(s, args, i, s.Container.Data, s.App.Start)
}

const slirp = "slirp4netns:allow_host_loopback=false,enable_ipv6=false,port_handler=slirp4netns"

// runArgs are the same for every container.
func runArgs(s *core.Site, name string) []string {
	return []string{"run", "--detach", "--replace", "--name", name, "--pull", "never", "--hostname", name,
		"--log-driver", "k8s-file", "--log-opt", "path=" + siteLog(s.ID) + "/app.log",
		"--sdnotify", "ignore", "--systemd", "false", "--no-healthcheck", // both need a systemd of the customer
		"--cgroups", "disabled", // it stays in the group of this service, and with that below the limits of the account
		"--image-volume", "ignore", // folders without a name would pile up on the disk with every start
		"--cap-drop", "all", "--cap-add", "chown,dac_override,fowner,fsetid,kill,net_bind_service,setgid,setuid", "--security-opt", "no-new-privileges"}
}

// volumes gives folders of the site to a container. first is the number of the first one on the shelf.
func volumes(all core.Mounts, first int) (args []string) {
	for n, m := range all {
		mode := "rw"
		if m.Read {
			mode = "ro"
		}
		args = append(args, "--volume", fmt.Sprintf("%s/%d:%s:%s", crate.Shelf, first+n, m.Path, mode))
	}
	return args
}

func finish(s *core.Site, args []string, i image, data bool, start string) ([]string, error) {
	// PostgreSQL is left out: over its socket it believes the name of the Linux user and asks for no password, so nobody
	// but postgres and the panel gets in.
	if d := "/run/mysqld"; data && exists(d) {
		args = append(args, "--volume", d+":"+d+":ro")
	}
	words, err := core.Words("start", start)
	if err != nil {
		return nil, err
	}
	return append(podmanLine(s, append(args, i.ID)...), words...), nil
}

// fleet starts several containers. The first one holds the network for all of them, with the way to the outside and the
// one port this server reaches; the program of the site comes last, when its helpers are on their way.
func fleet(s *core.Site, all images) (out []crate.Start, envs, lends []string, err error) {
	port := all.Now.inside(s.Container)
	if _, err := runLine(s, all.Now); err != nil { // says what is missing
		return nil, nil, nil, err
	}
	names := []string{"site"}
	if s.Container.Name != "" {
		names = append(names, s.Container.Name)
	}
	for _, x := range s.Container.Beside {
		names = append(names, x.Name)
	}
	for _, m := range s.Container.Mounts {
		lends = append(lends, m.Folder)
	}
	add := func(name string, i image, env string, mounts []string, data bool, start string) error {
		args := runArgs(s, name)
		pid := siteRun(s.ID) + "/" + name + ".pid"
		if args = append(args, "--conmon-pidfile", pid); len(out) == 0 {
			args = append(args, "--network", slirp, "--publish", fmt.Sprintf("127.0.0.1:%d:%d/tcp", s.App.Port, port))
			for _, n := range names {
				args = append(args, "--add-host", n+":127.0.0.1")
			}
		} else {
			args = append(args, "--network", "container:"+s.Container.Beside[0].Name)
		}
		args, err := finish(s, append(append(args, "--env-file", env), mounts...), i, data, start)
		out = append(out, crate.Start{Args: args, Pid: pid, Signal: i.Stop})
		return err
	}
	for n, x := range s.Container.Beside {
		i, ok := all.Beside[x.Name]
		if !ok || i.ID == "" {
			return nil, nil, nil, core.Conflict(core.Tf("The image of %s is not here yet.", "%s imajı henüz burada değil.", x.Name))
		}
		if slices.Contains(i.Ports, port) && !elsewhere(x) {
			return nil, nil, nil, core.Bad("compose", core.Tf("%s answers at port %d, and so does the program visitors reach. The containers of a site share their ports, so visitors could land at the wrong one. Give %s another port, often with a variable such as PORT.", "%s, %d portunda yanıt veriyor; ziyaretçilerin açtığı program da öyle. Bir sitenin kapsayıcıları portları paylaşır, ziyaretçiler yanlış programa düşebilir. %s için başka bir port verin; çoğu zaman PORT gibi bir değişkenle olur.", x.Name, port, x.Name))
		}
		if err := add(x.Name, i, fmt.Sprintf("%s/env%d", crate.Shelf, n), volumes(x.Mounts, len(lends)), false, x.Start); err != nil {
			return nil, nil, nil, err
		}
		envs = append(envs, envText(x.Env))
		for _, m := range x.Mounts {
			lends = append(lends, m.Folder)
		}
	}
	return out, envs, lends, add("site", all.Now, crate.Shelf+"/env", volumes(s.Container.Mounts, 0), s.Container.Data, s.App.Start)
}

var reWhere = regexp.MustCompile(`(?i)port|listen|addr|bind`)

// elsewhere tells whether somebody gave a container a command or an address of its own. Then it need not answer at the
// port its image speaks of.
func elsewhere(x core.Side) bool {
	if x.Start != "" {
		return true
	}
	for k := range x.Env {
		if reWhere.MatchString(k) {
			return true
		}
	}
	return false
}

func envText(env map[string]string) (out string) {
	for _, k := range sortedKeys(env) {
		out += k + "=" + env[k] + "\n"
	}
	return out
}

var containerUnit = tmpl("container", `# {{.S.Domain}} — written by the panel. Changes in this file are lost.
[Unit]
Description={{.Name}} {{.S.Domain}}
After=network-online.target
StartLimitIntervalSec=120
StartLimitBurst=10

[Service]
Type=notify
NotifyAccess=main
ExecStart={{.Start}}
WorkingDirectory=/
Restart=on-failure
RestartSec=3
TimeoutStartSec=120
KillMode=mixed
KillSignal={{.Signal}}
TimeoutStopSec={{.Patience}}
StandardOutput=append:{{.Log}}/app.log
StandardError=append:{{.Log}}/app.log
{{- range .Sandbox}}
{{.}}
{{- end}}

[Install]
WantedBy=multi-user.target
`)

// containerFiles writes what a site with a container needs beside the files of the web server.
func containerFiles(st *steps, s *core.Site) error {
	all := imagesOf(s.ID)
	etc, now, wait := siteEtc(s.ID), all.Now, 10
	start, signal := "/bin/false", "SIGTERM" // until the image is there
	whole := now.ID != "" && !slices.ContainsFunc(s.Container.Beside, func(x core.Side) bool { return all.Beside[x.Name].ID == "" })
	if whole {
		c, err := crateOf(context.Background(), s)
		if err != nil {
			return err
		}
		c.Runs, c.Door, c.Clear = siteRun(s.ID), s.App.Port, podmanLine(s, "rm", "--all", "--force", "--time", "0")
		if len(s.Container.Beside) > 0 {
			c.Fleet, c.Envs, c.Lends, err = fleet(s, all)
			wait = 40 // a database writes down what it has in memory
		} else {
			c.Args, err = runLine(s, now)
			for _, m := range s.Container.Mounts {
				c.Lends = append(c.Lends, m.Folder)
			}
		}
		if err != nil {
			return err
		}
		if _, own := s.App.Env["PORT"]; !own && s.Container.Inside != 0 { // many images ask this one where to listen
			c.Vars = fmt.Sprintf("PORT=%d\n", s.Container.Inside)
		}
		c.Vars += envText(s.App.Env)
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err := st.put(etc+"/crate.json", string(b), 0o600); err != nil {
			return err
		}
		start = "/usr/local/bin/" + brand.Bin + " crate " + etc + "/crate.json"
		if len(c.Fleet) == 0 && (now.Stop == "SIGQUIT" || now.Stop == "SIGINT") { // conmon passes on these and SIGTERM, and no other
			signal = now.Stop
		}
	}
	if err := st.put(etc+"/resolv.conf", askNames(resolvers...), 0o644); err != nil {
		return err
	}
	text, err := render(containerUnit, map[string]any{"S": s, "Name": brand.Name, "Sandbox": openSandbox(s), "Log": siteLog(s.ID), "Start": start, "Signal": signal, "Patience": wait})
	if err != nil {
		return err
	}
	return st.put(unitPath(s), text, 0o644)
}

// inCrate runs a program as the customer with all users of the container, beside the container and not in it. The
// program gets in as its input.
func inCrate(ctx context.Context, s *core.Site, c crate.Crate, in io.Reader, out io.Writer, log func(string)) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if _, err := write(siteEtc(s.ID)+"/resolv.conf", askNames(resolvers...), 0o644); err != nil { // not there when the site was of another kind until now
		return err
	}
	args := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--slice=" + slice(s.Account), "-p", "RuntimeMaxSec=3600"}
	for _, p := range openSandbox(s) {
		if !strings.HasPrefix(p, "Slice=") {
			args = append(args, "-p", p)
		}
	}
	if in == nil {
		in = strings.NewReader("")
	}
	return cmd{name: "systemd-run", args: append(args, "/usr/local/bin/"+brand.Bin, "crate", "-"), in: io.MultiReader(bytes.NewReader(append(b, '\n')), in), out: out, log: log}.run(ctx)
}

// podman runs one command of podman for a site.
func (e *Engine) podman(ctx context.Context, s *core.Site, login []byte, out io.Writer, log func(string), args ...string) error {
	c, err := crateOf(ctx, s)
	if err != nil {
		return err
	}
	c.Login, c.Args = string(login), podmanLine(s, args...)
	return inCrate(ctx, s, c, nil, out, log)
}

// Images

// diskLeft tells how much more of the disk an account may use, in bytes. No limit is a very large number.
func diskLeft(ctx context.Context, account string) int64 {
	a, err := owned(account)
	if err != nil || a.Disk <= 0 {
		return 1 << 62
	}
	s, _ := output(ctx, "du", "-sk", "--one-file-system", home(account))
	f := strings.Fields(s)
	if len(f) == 0 {
		return 1 << 62
	}
	kb, _ := strconv.ParseInt(f[0], 10, 64)
	return int64(a.Disk)<<20 - kb<<10
}

var errNoRoom = core.Conflict(core.T("The disk space of the account is not enough for this image. Delete something or choose a smaller image; many have a small form with alpine or slim in the tag.", "Hesabın disk alanı bu imaja yetmiyor. Bir şeyler silin ya da daha küçük bir imaj seçin; çoğunun etiketinde alpine ya da slim yazan küçük bir biçimi var."))

// fetch brings an image to the site. ref is a name with a tag or with a digest.
func (e *Engine) fetch(ctx context.Context, s *core.Site, ref string, log func(string)) (i image, err error) {
	login, err := s.Container.Login()
	if err != nil {
		return i, err
	}
	if diskLeft(ctx, s.Account) <= 0 {
		return i, errNoRoom
	}
	log("› " + ref)
	args := []string{"pull", "--quiet"}
	if login != nil {
		args = append(args, "--authfile", crate.Shelf+"/login")
	}
	var id bytes.Buffer
	if err := e.podman(ctx, s, login, &id, log, append(args, "docker://"+ref)...); err != nil {
		return i, pullError(ref, err)
	}
	last := strings.Fields(id.String())
	if len(last) == 0 || !reImageID.MatchString(last[len(last)-1]) {
		return i, errors.New("podman did not say which image it fetched")
	}
	i.ID = last[len(last)-1]
	var b bytes.Buffer
	if err := e.podman(ctx, s, nil, &b, nil, "image", "inspect", "--format", "json", i.ID); err != nil {
		return i, err
	}
	if err := i.read(b.Bytes()); err != nil {
		return i, err
	}
	i.Name, i.At = ref, time.Now().Unix()
	if diskLeft(ctx, s.Account) < 0 {
		if !imagesOf(s.ID).uses(i.ID) {
			_ = e.podman(ctx, s, nil, nil, nil, "rmi", i.ID)
		}
		return i, errNoRoom
	}
	log(fmt.Sprintf("  %s · %d MB", i.Digest, i.Size>>20))
	return i, nil
}

var reImageID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// read takes what is needed from the description of an image. Whoever made the image wrote it.
func (i *image) read(b []byte) error {
	var all []struct {
		Digest string
		Size   int64
		Config struct {
			ExposedPorts, Volumes map[string]any
			StopSignal            string
		}
	}
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	if len(all) != 1 {
		return errors.New("podman describes no image")
	}
	x := all[0]
	if _, err := core.ImageAt("x", x.Digest); err != nil {
		return err
	}
	i.Digest, i.Size, i.Stop = x.Digest, x.Size, ""
	if x.Config.StopSignal == "SIGQUIT" || x.Config.StopSignal == "SIGINT" || x.Config.StopSignal == "SIGTERM" {
		i.Stop = x.Config.StopSignal
	}
	i.Ports, i.Keeps = nil, nil
	for p := range x.Config.ExposedPorts {
		p, proto, _ := strings.Cut(p, "/")
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 && proto != "udp" && proto != "sctp" {
			i.Ports = append(i.Ports, n)
		}
	}
	slices.Sort(i.Ports)
	for v := range x.Config.Volumes {
		if len(v) < 500 && strings.HasPrefix(v, "/") && len(i.Keeps) < 30 {
			i.Keeps = append(i.Keeps, path.Clean(v))
		}
	}
	slices.Sort(i.Keeps)
	return nil
}

// imageGone is the code of an error: the registry answers and does not have it.
const imageGone = "image_gone"

// pullError says in plain words why an image did not come.
func pullError(ref string, err error) error {
	host, _, _ := strings.Cut(ref, "/")
	said := strings.ToLower(err.Error())
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(said, w) })
	}
	code := "image"
	msg := core.Tf("%s could not be fetched. The log shows why.", "%s alınamadı. Nedeni günlükte yazıyor.", ref)
	switch {
	case has("toomanyrequests", "too many requests", "rate limit"):
		msg = core.Tf("%s lets nobody fetch more images from this server for now. Wait some hours, or write a user name and a password for it.", "%s şu an bu sunucuya daha fazla imaj vermiyor. Birkaç saat bekleyin ya da kullanıcı adı ve parola yazın.", host)
	case has("no space left", "disk quota exceeded"):
		return errNoRoom.With(err)
	case has("no image found in", "no matching manifest", "no child with platform"):
		msg = core.Tf("%s is not made for the processor of this server.", "%s bu sunucunun işlemcisi için hazırlanmamış.", ref)
	case has("unauthorized", "denied", "authentication required", "forbidden", "invalid username/password"):
		msg = core.Tf("%s does not hand out this image: it is not there, or it needs a user name and a password.", "%s bu imajı vermiyor: ya böyle bir imaj yok ya da kullanıcı adı ve parola istiyor.", host)
	case has("manifest unknown", "not found", "name unknown"):
		code = imageGone
		msg = core.Tf("There is no image %s. Look at the name and at what stands behind the colon.", "%s adında bir imaj yok. Ada ve iki noktadan sonrasına bakın.", ref)
	case has("no such host", "connection refused", "i/o timeout", "timeout", "network is unreachable", "server misbehaving", "http response to https"):
		msg = core.Tf("%s does not answer. Look at the name, or try again later.", "%s yanıt vermiyor. Ada bakın ya da sonra yeniden deneyin.", host)
	}
	return (&core.Error{Status: 422, Code: code, Field: "image", Msg: msg}).With(err)
}

// there tells whether an image still lies in the folder of the site.
func (i image) there(s *core.Site) bool {
	if !reImageID.MatchString(i.ID) {
		return false
	}
	root, err := os.OpenRoot(siteDir(s))
	if err != nil {
		return false
	}
	defer root.Close()
	_, err = root.Stat(crate.Store + "/overlay-images/" + i.ID)
	return err == nil
}

// tidy throws away images a site does not run any more.
func (e *Engine) tidy(ctx context.Context, s *core.Site) {
	all := imagesOf(s.ID)
	var b bytes.Buffer
	if err := e.podman(ctx, s, nil, &b, nil, "images", "--all", "--quiet", "--no-trunc"); err != nil {
		return
	}
	for _, id := range slices.Compact(strings.Fields(b.String())) {
		if id = strings.TrimPrefix(id, "sha256:"); reImageID.MatchString(id) && !all.uses(id) {
			_ = e.podman(ctx, s, nil, nil, nil, "rmi", id)
		}
	}
}

// Changes

// crates holds one lock for every site with a container, because fetching an image takes long and the lock of the engine
// would keep everybody else waiting.
var crates sync.Map

func lockCrate(id int64) func() {
	m, _ := crates.LoadOrStore(id, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

func (e *Engine) applyLocked(ctx context.Context, s core.Site, log func(string)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.applySite(ctx, s, log)
}

// applyContainer is applySite for a site that has or had a container. The image is fetched while the old program of the
// site still runs, and without keeping other sites waiting.
func (e *Engine) applyContainer(ctx context.Context, s core.Site, log func(string)) error {
	if err := s.Clean(); err != nil {
		return err
	}
	defer lockCrate(s.ID)()
	old, err := siteByID(s.ID)
	fresh := err != nil
	if !fresh && old.Account != s.Account {
		return core.ErrDenied
	}
	if s.Kind != core.KindContainer {
		if err := e.applyLocked(ctx, s, log); err != nil {
			return err
		}
		return dropCrate(&s)
	}
	if _, there := needed(&s); !there {
		log("› podman")
		if err := e.install(ctx, "podman", log); err != nil {
			return err
		}
	}
	full := s
	s.Container.Password = "" // is not written down here
	empty := !exists(siteDir(&s))
	if fresh {
		// Its folder has to be there before the image can come, and its page tells visitors to wait.
		first := s
		first.App.Stopped = true
		if err := e.applyLocked(ctx, first, log); err != nil {
			return err
		}
	}
	undo := func(err error) error {
		if fresh {
			e.mu.Lock()
			defer e.mu.Unlock()
			return errors.Join(err, dropCrate(&s), e.removeSite(context.WithoutCancel(ctx), s.ID, empty))
		}
		return err
	}
	had := imagesOf(s.ID)
	next := had
	if s.Container.Image != had.Now.Name || !had.Now.there(&s) {
		ref := s.Container.Image
		if ref == had.Now.Name { // it was here, so the same version comes back
			if ref, err = core.ImageAt(ref, had.Now.Digest); err != nil {
				return err
			}
		}
		next.Now, err = e.fetch(ctx, &full, ref, log)
		if err != nil && ref != s.Container.Image && core.AsError(err).Code == imageGone {
			log("▲ " + core.T("Nobody hands out this version any more. The newest one comes instead.", "Bu sürümü artık kimse vermiyor. Yerine en yenisi geliyor.").EN)
			next.Now, err = e.fetch(ctx, &full, s.Container.Image, log)
		}
		switch {
		case err != nil && s.App.Stopped && s.Container.Image == had.Now.Name:
			log("▲ " + core.AsError(err).Msg.EN) // it is off, and it comes when somebody switches it on
			next = had
		case err != nil && had.Now.ID != "":
			// It ran before, or it comes from a backup: nothing is thrown away. What is here goes on.
			if s.Container.Image == had.Now.Name && had.Before.there(&s) {
				err = errors.Join(err, images{Now: had.Before, Before: had.Now, Beside: had.Beside}.save(s.ID))
			}
			return err
		case err != nil:
			return undo(err)
		default:
			next.Now.Name = s.Container.Image
			if ref == s.Container.Image {
				next.Before = image{}
			}
			if err := next.save(s.ID); err != nil {
				return undo(err)
			}
		}
	}
	if next.Beside, err = e.beside(ctx, &full, had.Beside, log); err != nil {
		if fresh {
			return undo(err)
		}
		if !s.App.Stopped {
			if had.Now.there(&s) {
				err = errors.Join(err, had.save(s.ID))
			}
			return err
		}
		log("▲ " + core.AsError(err).Msg.EN)
	}
	if err := next.save(s.ID); err != nil {
		return undo(err)
	}
	if err := e.applyLocked(ctx, s, log); err != nil {
		if !fresh {
			err = errors.Join(err, had.save(s.ID))
		}
		return undo(err)
	}
	for _, x := range s.Container.Beside {
		if lost := next.Beside[x.Name].lost(core.Container{Mounts: x.Mounts}); len(lost) > 0 {
			log("▲ " + x.Name + ", " + strings.Join(lost, ", ") + ": " + core.T("this image keeps its data there, and it is gone after every start. Give the container a folder of the site for it.", "bu imaj verisini orada tutar ve her başlatmada silinir. Kapsayıcıya bunun için sitenin bir klasörünü verin.").EN)
		}
	}
	if lost := next.Now.lost(s.Container); len(lost) > 0 {
		log("▲ " + strings.Join(lost, ", ") + ": " + core.T("this image keeps its data there, and it is gone after every start. Give the container a folder of the site for it.", "bu imaj verisini orada tutar ve her başlatmada silinir. Kapsayıcıya bunun için sitenin bir klasörünü verin.").EN)
	}
	if state, _ := unitNow(ctx, &s); !s.Suspended && !s.App.Stopped && state != "active" {
		log("▲ " + core.T("The container does not stay running yet. The last it said:", "Kapsayıcı henüz ayakta kalmıyor. Son söyledikleri:").EN)
		for _, l := range plainLog(lastLines(siteLog(s.ID)+"/app.log", 15)) {
			log("  " + l)
		}
	}
	if !next.same(had) {
		e.tidy(ctx, &s)
	}
	return nil
}

// beside fetches what the containers beside the first one run. What is here stays as it is, and what was here comes back in
// the same version. With an error comes what is there anyway.
func (e *Engine) beside(ctx context.Context, s *core.Site, had map[string]image, log func(string)) (map[string]image, error) {
	out := map[string]image{}
	var bad error
	for _, x := range s.Container.Beside {
		old, known := had[x.Name]
		known = known && old.Name == x.Image
		if known {
			out[x.Name] = old
			if old.there(s) {
				continue
			}
		}
		i, err := image{}, error(nil)
		if ref := x.Image; known {
			if ref, err = core.ImageAt(old.Name, old.Digest); err == nil {
				i, err = e.fetch(ctx, s, ref, log)
			}
		}
		if !known || err != nil && core.AsError(err).Code == imageGone {
			i, err = e.fetch(ctx, s, x.Image, log)
		}
		if err != nil {
			bad = errors.Join(bad, err)
			continue
		}
		i.Name = x.Image
		out[x.Name] = i
	}
	return out, bad
}

// reviveContainer is the repair of the doctor: everything is written anew, an image that is gone comes back, and the
// container starts.
func (e *Engine) reviveContainer(ctx context.Context, id int64, log func(string)) error {
	now, err := siteByID(id)
	if err != nil {
		return err
	}
	if err := e.applyContainer(ctx, now, log); err != nil || now.Suspended || now.App.Stopped {
		return err
	}
	return e.startUnit(ctx, &now, true, log)
}

// useImage starts a site with another version of its image.
func (e *Engine) useImage(ctx context.Context, s *core.Site, all images, log func(string)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := all.save(s.ID); err != nil {
		return err
	}
	st := &steps{changed: map[string]bool{}}
	if err := siteFiles(st, seen(*s)); err != nil {
		st.back()
		return err
	}
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if s.Suspended || s.App.Stopped {
		return nil
	}
	return e.startUnit(ctx, s, true, log)
}

// unitNow tells how the program of a site is and how often systemd has started it again by itself.
func unitNow(ctx context.Context, s *core.Site) (state string, again int) {
	text, _ := output(ctx, "systemctl", "show", s.Unit(), "-p", "ActiveState", "-p", "NRestarts")
	for l := range strings.Lines(text) {
		switch k, v, _ := strings.Cut(strings.TrimSpace(l), "="); k {
		case "ActiveState":
			state = v
		case "NRestarts":
			again, _ = strconv.Atoi(v)
		}
	}
	return state, again
}

// patience is how long a new version may take until it answers.
const patience = 90 * time.Second

// replies waits until the program of a site answers with anything at all. It gives up at once when the program ends again
// and again.
func replies(ctx context.Context, s *core.Site, most time.Duration) bool {
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	_, began := unitNow(ctx, s)
	for end := time.Now().Add(most); ; time.Sleep(time.Second) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", s.App.Port), nil)
		if err != nil {
			return false
		}
		req.Host = s.Domain
		req.Header.Set("X-Forwarded-Proto", "https")
		if r, err := client.Do(req); err == nil {
			_ = r.Body.Close()
			return true
		}
		if state, n := unitNow(ctx, s); n >= began+3 || state == "failed" || state == "inactive" {
			return false
		}
		if ctx.Err() != nil || time.Now().After(end) {
			return false
		}
	}
}

// renewImage looks whether the name of the image leads to a newer version by now and moves the site to it. With back it
// goes to the version from before. When the site answered until now and the other version does not, everything goes back.
func (e *Engine) renewImage(ctx context.Context, id int64, password string, back bool, log func(string)) (*core.Running, error) {
	defer lockCrate(id)()
	s, err := siteByID(id)
	if err != nil {
		return nil, err
	}
	had := imagesOf(id)
	if s.Kind != core.KindContainer || had.Now.ID == "" {
		return nil, core.Conflict(core.T("This site has no container.", "Bu sitenin kapsayıcısı yok."))
	}
	next := images{Now: had.Before, Before: had.Now, Beside: had.Beside}
	if back {
		if had.Before.ID == "" {
			return nil, core.Conflict(core.T("There is no version from before.", "Önceki bir sürüm yok."))
		}
		if !had.Before.there(&s) {
			ref, err := core.ImageAt(had.Before.Name, had.Before.Digest)
			if err != nil {
				return nil, err
			}
			full := s
			full.Container.Password = password
			if next.Now, err = e.fetch(ctx, &full, ref, log); err != nil {
				return nil, err
			}
			next.Now.Name = had.Before.Name
		}
	} else {
		full := s
		full.Container.Password = password
		if next.Now, err = e.fetch(ctx, &full, s.Container.Image, log); err != nil {
			return nil, err
		}
		next.Beside = map[string]image{}
		for _, x := range s.Container.Beside {
			if next.Beside[x.Name], err = e.fetch(ctx, &full, x.Image, log); err != nil {
				return nil, err
			}
		}
		if next.Now.ID == had.Now.ID {
			next.Before = had.Before
		}
		if next.same(had) {
			log("  " + core.T("This is the newest version already.", "Bu zaten en yeni sürüm.").EN)
			had.Now.Digest, had.Now.At = next.Now.Digest, next.Now.At
			return running(&s), had.save(id)
		}
	}
	on := !s.Suspended && !s.App.Stopped
	was := on && replies(ctx, &s, 0)
	err = e.useImage(ctx, &s, next, log)
	if err == nil && on && !replies(ctx, &s, patience) {
		if !was {
			log("▲ " + core.T("It does not answer yet, and neither did the version before.", "Henüz yanıt vermiyor; önceki sürüm de vermiyordu.").EN)
			return running(&s), nil
		}
		for _, l := range plainLog(lastLines(siteLog(id)+"/app.log", 15)) {
			log("  " + l)
		}
		err = core.Conflict(core.T("The new version does not answer, so the site runs the old one again. The log shows what it said.", "Yeni sürüm yanıt vermiyor, bu yüzden site yine eskisiyle çalışıyor. Ne dediği günlükte."))
	}
	if err != nil {
		if bad := e.useImage(context.WithoutCancel(ctx), &s, had, log); bad != nil {
			return nil, errors.Join(err, bad)
		}
		e.tidy(context.WithoutCancel(ctx), &s)
		return nil, err
	}
	e.tidy(ctx, &s)
	return running(&s), nil
}

// dropCrate throws away everything podman kept for a site.
func dropCrate(s *core.Site) error {
	for _, f := range []string{"images.json", "crate.json", "resolv.conf"} {
		if err := drop(siteEtc(s.ID) + "/" + f); err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(siteDir(s))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(crate.Store)
}

func (e *Engine) containers() {
	add(e, "site.image", func(ctx context.Context, in struct {
		ID       int64
		Password string
		Back     bool
	}, log func(string)) (any, error) {
		return e.renewImage(ctx, in.ID, in.Password, in.Back, log)
	})
}

// crated tells whether a site has a container, or has one until now.
func crated(s *core.Site) bool {
	if s.Kind == core.KindContainer {
		return true
	}
	old, err := siteByID(s.ID)
	return err == nil && old.Kind == core.KindContainer
}

// ownersOf tells whose files are in order in the folder of a site. Those of the users inside a container belong there.
func ownersOf(s *core.Site, uid int) func(int) bool {
	if s.Kind == core.KindContainer {
		b, _ := os.ReadFile("/etc/subuid")
		for _, r := range readRanges(string(b)) {
			if r.name == s.Account && r.from >= firstRange {
				return func(n int) bool { return n == uid || n >= r.from && n < r.from+r.count }
			}
		}
	}
	return func(n int) bool { return n == uid }
}

// The log

// conmon writes the time, the stream and whether the line is whole in front of every line.
var reLogged = regexp.MustCompile(`^(\d{4}-\d\d-\d\d)T(\d\d:\d\d:\d\d)\S* (?:stdout|stderr) [FP] `)

// plainLog turns the lines of a container into something people read.
func plainLog(lines []string) []string {
	for i, l := range lines {
		lines[i] = reLogged.ReplaceAllString(l, "$1 $2 ")
	}
	return lines
}
