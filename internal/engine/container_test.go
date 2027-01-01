package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/crate"
)

func boxed() *core.Site {
	return &core.Site{ID: 7, Account: "ali", Domain: "a.example", Dir: "a.example", Kind: core.KindContainer, App: core.App{Port: 20007},
		Container: core.Container{Image: "docker.io/library/nginx:1.29", Mounts: []core.Mount{{Folder: "data", Path: "/data"}, {Folder: "site.conf", Path: "/etc/nginx/site.conf", Read: true}}}}
}

// A container needs more than other programs. This test names every line that differs, so that none is opened by chance.
func TestContainerSandbox(t *testing.T) {
	s := boxed()
	closed, open := sandbox(s), openSandbox(s)
	gone, more := []string{}, []string{}
	for _, l := range closed {
		if !slices.Contains(open, l) {
			name, _, _ := strings.Cut(l, "=")
			gone = append(gone, name)
		}
	}
	for _, l := range open {
		if !slices.Contains(closed, l) {
			more = append(more, l)
		}
	}
	slices.Sort(gone)
	want := []string{"CapabilityBoundingSet", "Group", "PrivateUsers", "ProtectHostname", "ProtectKernelLogs", "ProtectKernelTunables", "RemoveIPC", "RestrictNamespaces", "RestrictSUIDSGID", "SystemCallFilter", "User"}
	if len(ownUsers()) == 0 {
		want = slices.DeleteFunc(want, func(s string) bool { return s == "PrivateUsers" })
	}
	if !slices.Equal(gone, want) {
		t.Errorf("not in the sandbox of a container any more: %q", gone)
	}
	if len(more) != 5 || !slices.Contains(more, "CapabilityBoundingSet=CAP_SETUID CAP_SETGID CAP_SYS_ADMIN") {
		t.Errorf("new in the sandbox of a container: %q", more)
	}
	for _, l := range []string{"NoNewPrivileges=yes", "PrivateDevices=yes", "ProtectSystem=strict", "ProtectHome=tmpfs", "ProtectProc=invisible", "ProtectControlGroups=yes", "Slice=" + slice("ali")} {
		if !slices.Contains(open, l) {
			t.Errorf("%s is gone", l)
		}
	}
	hidden := strings.Join(open, "\n")
	for _, d := range []string{brand.Etc, brand.Log, brand.Run} {
		if !strings.Contains(hidden, d+":ro") {
			t.Errorf("%s is open", d)
		}
	}
	// Other kinds keep every line they had.
	s.Kind = core.KindNode
	if !slices.Equal(sandbox(s), closed) {
		t.Error("the sandbox depends on the kind")
	}
}

func TestRunLine(t *testing.T) {
	s := boxed()
	i := image{ID: strings.Repeat("a", 64), Ports: []int{80, 443}}
	s.App.Start = `serve --privileged "a b"`
	s.App.Env = map[string]string{"SECRET": "hush"}
	line, err := runLine(s, i)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.Index(line, i.ID)
	if at < 0 || !slices.Equal(line[at+1:], []string{"serve", "--privileged", "a b"}) {
		t.Errorf("what comes after the image is for the program in it: %q", line)
	}
	all := " " + strings.Join(line[:at], " ") + " "
	for _, want := range []string{" --publish 127.0.0.1:20007:80/tcp ", " --cap-drop all ", " --security-opt no-new-privileges ", " --pull never ", "allow_host_loopback=false", " --volume /mnt/0:/data:rw ", " --volume /mnt/1:/etc/nginx/site.conf:ro ", " --env-file /mnt/env ", "/" + crate.Store + " "} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is missing in %s", want, all)
		}
	}
	for _, never := range []string{"--privileged", "=host", " host", "--device", "sys_admin", "net_admin", "net_raw", "hush", "SECRET", "/data:/data", "mysqld"} {
		if strings.Contains(all, never) {
			t.Errorf("%q is in %s", never, all)
		}
	}
	if strings.Count(all, "--publish") != 1 {
		t.Error("more than one port")
	}
	s.App.Start = `a "b`
	if _, err := runLine(s, i); err == nil {
		t.Error("an open quotation mark passed")
	}
	s.App.Start = ""
	if _, err := runLine(s, image{ID: i.ID}); err == nil {
		t.Error("nobody knows the port, and still it started")
	}
}

func TestImageInside(t *testing.T) {
	for _, c := range []struct {
		own   int
		ports []int
		want  int
	}{{0, []int{443, 80}, 80}, {0, []int{5000, 8080}, 8080}, {0, []int{2368}, 2368}, {0, nil, 0}, {9000, []int{80}, 9000}} {
		if got := (image{Ports: c.ports}).inside(core.Container{Inside: c.own}); got != c.want {
			t.Errorf("%v: %d", c, got)
		}
	}
	i := image{Keeps: []string{"/var/lib/data", "/logs"}}
	if got := i.lost(core.Container{Mounts: []core.Mount{{Folder: "a", Path: "/var/lib"}}}); !slices.Equal(got, []string{"/logs"}) {
		t.Error(got)
	}
}

func TestReadImage(t *testing.T) {
	sum := "sha256:" + strings.Repeat("0f", 32)
	var i image
	if err := i.read([]byte(`[{"Digest":"` + sum + `","Size":1048576,"Config":{"ExposedPorts":{"8080/tcp":{},"53/udp":{},"80":{},"x/tcp":{},"99999/tcp":{}},"Volumes":{"/data/":{},"x":{}},"StopSignal":"SIGQUIT"}}]`)); err != nil {
		t.Fatal(err)
	}
	if i.Digest != sum || !slices.Equal(i.Ports, []int{80, 8080}) || !slices.Equal(i.Keeps, []string{"/data"}) || i.Stop != "SIGQUIT" || i.Size != 1<<20 {
		t.Errorf("%+v", i)
	}
	if err := i.read([]byte(`[{"Digest":"` + sum + `","Config":{"StopSignal":"SIGKILL\nExecStart=/bin/sh"}}]`)); err != nil || i.Stop != "" || i.Ports != nil {
		t.Errorf("%+v %v", i, err)
	}
	for _, bad := range []string{``, `[]`, `[{"Digest":"latest"}]`, `[{},{}]`} {
		if i.read([]byte(bad)) == nil {
			t.Errorf("%s passed", bad)
		}
	}
}

func TestPickRange(t *testing.T) {
	usual := []idRange{{"ali", 100000, 65536}, {"veli", 165536, 65536}}
	from, there, err := pickRange("ali", usual, usual)
	if err != nil || there || from != firstRange {
		t.Fatal(from, there, err)
	}
	ali := idRange{"ali", firstRange, rangeSize}
	if from, there, _ = pickRange("ali", append(usual, ali), []idRange{ali}); !there || from != firstRange {
		t.Error("an account keeps its numbers:", from, there)
	}
	if from, there, _ = pickRange("veli", append(usual, ali), []idRange{ali}); there || from != firstRange+rangeSize {
		t.Error("two accounts would share numbers:", from, there)
	}
	// Somebody else took some by hand, in only one of the files and across two of our steps.
	hand := idRange{"root", firstRange + rangeSize/2, rangeSize}
	if from, _, _ = pickRange("ali", nil, []idRange{hand}); from != firstRange+2*rangeSize {
		t.Error(from)
	}
	if _, _, err = pickRange("ali", []idRange{{"root", firstRange, lastRange - firstRange}}, nil); err == nil {
		t.Error("there is no room left, and still something was given out")
	}
	seen := map[int]string{}
	var list []idRange
	for _, n := range []string{"a", "b", "c", "d"} {
		from, _, err := pickRange(n, list, list)
		if err != nil || seen[from] != "" {
			t.Fatalf("%s and %s share %d", n, seen[from], from)
		}
		seen[from], list = n, append(list, idRange{n, from, rangeSize})
	}
	if got := readRanges("a:1:2\n\nbroken\nb:x:3\nc:4:5\n"); !slices.Equal(got, []idRange{{"a", 1, 2}, {"c", 4, 5}}) {
		t.Error(got)
	}
}

// A container reaches every port of the DNS server it is given. So it never gets one on this machine.
func TestAskNames(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) string {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}
	up := put("up", "nameserver 192.0.2.1\nnameserver 2001:db8::1\nnameserver 192.0.2.1\n")
	stub := put("stub", "# x\nnameserver 127.0.0.53\noptions edns0\n")
	own := put("own", "nameserver 127.0.0.1\nnameserver ::1\nnameserver ::ffff:127.0.0.1\nnameserver 0.0.0.0\nnameserver fe80::1%eth0\nnameserver 1.2.3.4; x\n")
	for _, c := range []struct {
		files []string
		want  string
	}{
		{[]string{up, stub}, "nameserver 192.0.2.1\nnameserver 2001:db8::1\n"}, {[]string{dir + "/none", up}, "nameserver 192.0.2.1\nnameserver 2001:db8::1\n"},
		{[]string{dir + "/none", stub}, "nameserver 9.9.9.9\nnameserver 1.1.1.1\n"}, {[]string{own}, "nameserver 9.9.9.9\nnameserver 1.1.1.1\n"},
	} {
		if got := askNames(c.files...); got != c.want {
			t.Errorf("%q: %q", c.files, got)
		}
	}
}

func TestPullError(t *testing.T) {
	for said, want := range map[string]string{
		"toomanyrequests: You have reached your pull rate limit": "lets nobody fetch", "requested access to the resource is denied": "does not hand out", "manifest unknown": "There is no image", "dial tcp: lookup x: no such host": "does not answer", "write /x: disk quota exceeded": "disk space", "something else": "could not be fetched",
	} {
		if got := core.AsError(pullError("ghcr.io/a/b:1", errors.New(said))); !strings.Contains(got.Msg.EN, want) || got.Msg.TR == "" {
			t.Errorf("%s: %s", said, got.Msg.EN)
		}
	}
}

func TestPlainLog(t *testing.T) {
	got := plainLog([]string{"2026-12-31T17:54:05.123456789+00:00 stderr F hello  world", "2026-12-31T17:54:05.1Z stdout P half", "a line of PHP stdout F x"})
	if !slices.Equal(got, []string{"2026-12-31 17:54:05 hello  world", "2026-12-31 17:54:05 half", "a line of PHP stdout F x"}) {
		t.Errorf("%q", got)
	}
}

func TestFleet(t *testing.T) {
	s := boxed()
	s.App.Env = map[string]string{"SECRET": "hush"}
	s.Container.Name = "app"
	s.Container.Beside = []core.Side{
		{Name: "db", Image: "docker.io/library/mariadb:11", Mounts: []core.Mount{{Folder: "data/db", Path: "/var/lib/mysql"}}, Env: map[string]string{"PASSWORD": "quiet"}},
		{Name: "cache", Image: "docker.io/library/redis:7", Start: `redis-server --save ""`, Mounts: []core.Mount{{Folder: "data/cache", Path: "/data", Read: true}}},
	}
	id := func(c string) string { return strings.Repeat(c, 64) }
	all := images{Now: image{ID: id("a"), Ports: []int{80}}, Beside: map[string]image{"db": {ID: id("b")}, "cache": {ID: id("c"), Stop: "SIGINT"}}}
	run, envs, lends, err := fleet(s, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(run) != 3 || !slices.Equal(lends, []string{"data", "site.conf", "data/db", "data/cache"}) || !slices.Equal(envs, []string{"PASSWORD=quiet\n", ""}) {
		t.Fatalf("%+v %q %q", run, lends, envs)
	}
	text := func(n int) string { return " " + strings.Join(run[n].Args, " ") + " " }
	for n, want := range [][]string{
		{" --name db ", " --publish 127.0.0.1:20007:80/tcp ", "allow_host_loopback=false", " --add-host db:127.0.0.1 ", " --add-host app:127.0.0.1 ", " --volume /mnt/2:/var/lib/mysql:rw ", " --env-file /mnt/env0 ", id("b")},
		{" --name cache ", " --network container:db ", " --volume /mnt/3:/data:ro ", " --env-file /mnt/env1 ", id("c") + " redis-server --save  "},
		{" --name site ", " --network container:db ", " --volume /mnt/0:/data:rw ", " --volume /mnt/1:/etc/nginx/site.conf:ro ", " --env-file /mnt/env ", id("a")},
	} {
		for _, w := range append(want, " --cap-drop all ", " --security-opt no-new-privileges ", " --pull never ", " --conmon-pidfile ") {
			if !strings.Contains(text(n), w) {
				t.Errorf("%d: %q is missing in %s", n, w, text(n))
			}
		}
		if strings.Contains(text(n), "hush") || strings.Contains(text(n), "quiet") || n > 0 && strings.Contains(text(n), "--publish") {
			t.Errorf("%d: %s", n, text(n))
		}
	}
	if run[1].Signal != "SIGINT" {
		t.Error("the signal is lost")
	}
	// Two at one port: visitors would reach whoever came first.
	all.Beside["db"] = image{ID: id("b"), Ports: []int{80, 443}}
	if _, _, _, err := fleet(s, all); err == nil || !strings.Contains(err.Error(), "db answers at port 80") {
		t.Errorf("two at one port: %v", err)
	}
	s.Container.Beside[0].Env["HTTP_PORT"] = "8081"
	if _, _, _, err := fleet(s, all); err != nil {
		t.Errorf("it was given another port: %v", err)
	}
	delete(all.Beside, "cache")
	if _, _, _, err := fleet(s, all); err == nil {
		t.Error("it starts without an image")
	}
}
