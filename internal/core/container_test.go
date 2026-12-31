package core

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestImageName(t *testing.T) {
	sum := "sha256:" + strings.Repeat("a1", 32)
	for in, want := range map[string]string{
		"nginx":                                   "docker.io/library/nginx:latest",
		" nginx:1.29 ":                            "docker.io/library/nginx:1.29",
		"docker pull nginx:1.29":                  "docker.io/library/nginx:1.29",
		"owner/app":                               "docker.io/owner/app:latest",
		"docker.io/nginx":                         "docker.io/library/nginx:latest",
		"index.docker.io/library/nginx:1":         "docker.io/library/nginx:1",
		"https://hub.docker.com/_/postgres":       "docker.io/library/postgres:latest",
		"https://hub.docker.com/r/louis/kuma/":    "docker.io/louis/kuma:latest",
		"hub.docker.com/r/louis/kuma/tags?page=2": "docker.io/louis/kuma:latest",
		"ghcr.io/owner/app":                       "ghcr.io/owner/app:latest",
		"GHCR.io/owner/app:V1.2":                  "ghcr.io/owner/app:V1.2",
		"registry.example.com:5000/a/b/c:x_y":     "registry.example.com:5000/a/b/c:x_y",
		"ghcr.io/owner/app@" + sum:                "ghcr.io/owner/app@" + sum,
		"ghcr.io/owner/app:1@" + sum:              "ghcr.io/owner/app@" + sum,
		"owner/my__app.x-y":                       "docker.io/owner/my__app.x-y:latest",

		"": "", "-v": "", "--privileged": "", "nginx -v /:/host": "", "nginx;id": "", "$(id)": "", "nginx\nx": "", "NGINX": "", "../x": "", "a//b": "", "/etc/passwd": "", "nginx:": "", "nginx:-x": "",
		"nginx@sha256:12": "", "nginx@md5:" + strings.Repeat("a", 32): "", "localhost/x": "", "localhost:5000/x": "", "127.0.0.1:6379/x": "", "127.0.0.1/x": "", "[::1]:5000/x": "", "ghcr.io:99999/x": "", "ghcr.io:0/x": "",
		"docker-archive:/etc/x": "", "oci:/etc": "", "dir:/etc/gockpit": "", "ghcr.io/": "", "ghcr..io/x": "", "-x.io/y": "", "hub.docker.com/u/x": "", "user:pw@ghcr.io/x": "", strings.Repeat("a", 300): "",
	} {
		got, err := ImageName("image", in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("ImageName(%q) = %q, %v, want %q", in, got, err, want)
		}
		if err == nil {
			if again, err := ImageName("image", got); err != nil || again != got {
				t.Errorf("%q does not stay as it is: %q, %v", got, again, err)
			}
		}
	}
}

func TestImageAt(t *testing.T) {
	sum, other := "sha256:"+strings.Repeat("a1", 32), "sha256:"+strings.Repeat("b2", 32)
	for in, want := range map[string]string{"nginx:1.29": "docker.io/library/nginx@" + sum, "registry.example.com:5000/a:1": "registry.example.com:5000/a@" + sum, "ghcr.io/a/b@" + other: "ghcr.io/a/b@" + sum} {
		if got, err := ImageAt(in, sum); err != nil || got != want {
			t.Errorf("ImageAt(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ImageAt("nginx", "latest"); err == nil {
		t.Error("a tag passed as a digest")
	}
}

// Folders come as text from forms and the command line, as a list from other programs, and as they are kept.
func TestMountsAsText(t *testing.T) {
	for _, in := range []string{`"data:/data\nx:/y:ro"`, `["data:/data","x:/y:ro"]`, `[{"folder":"data","path":"/data"},{"folder":"x","path":"/y","read":true}]`} {
		c := Container{Mounts: Mounts{{Folder: "old", Path: "/old"}, {}, {}}}
		if err := json.Unmarshal([]byte(`{"mounts":`+in+`}`), &c); err != nil || c.Mounts.String() != "data:/data\nx:/y:ro" {
			t.Errorf("%s: %q %v", in, c.Mounts, err)
		}
	}
	for _, in := range []string{`""`, `[]`, `null`} {
		c := Container{Mounts: Mounts{{Folder: "old", Path: "/old"}}}
		if err := json.Unmarshal([]byte(`{"mounts":`+in+`}`), &c); err != nil || len(c.Mounts) != 0 {
			t.Errorf("%s: %q %v", in, c.Mounts, err)
		}
	}
	if err := json.Unmarshal([]byte(`"data"`), &Mounts{}); err == nil {
		t.Error("a folder without a place passed")
	}
}

func TestMounts(t *testing.T) {
	all, err := ParseMounts("data:/var/lib/data\n\n conf/site.conf : /etc/nginx/conf.d/default.conf : ro \n")
	if err != nil || len(all) != 2 || all[0] != (Mount{Folder: "data", Path: "/var/lib/data"}) || all[1] != (Mount{Folder: "conf/site.conf", Path: "/etc/nginx/conf.d/default.conf", Read: true}) {
		t.Fatal(all, err)
	}
	if all[0].String() != "data:/var/lib/data" || all[1].String() != "conf/site.conf:/etc/nginx/conf.d/default.conf:ro" {
		t.Error(all[0], all[1])
	}
	for _, bad := range []string{"data", "data:/x:z", "data:/x:ro:rw", "data:/x:U"} {
		if _, err := ParseMounts(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	clean := func(m ...Mount) ([]Mount, error) {
		c := Container{Image: "nginx", Mounts: m}
		err := c.clean()
		return c.Mounts, err
	}
	// ".." cannot leave the folder of the site: what is left of it lies below.
	if got, err := clean(Mount{Folder: "../../etc/passwd", Path: "/x/../y//z/"}); err != nil || got[0].Folder != "etc/passwd" || got[0].Path != "/y/z" {
		t.Error(got, err)
	}
	for _, m := range []Mount{
		{Folder: "", Path: "/x"}, {Folder: ".", Path: "/x"}, {Folder: "/", Path: "/x"}, {Folder: "..", Path: "/x"}, {Folder: ".home", Path: "/x"}, {Folder: "a/.git", Path: "/x"}, {Folder: "a b", Path: "/x"}, {Folder: "a,b", Path: "/x"}, {Folder: "a\nb", Path: "/x"},
		{Folder: "a", Path: ""}, {Folder: "a", Path: "/"}, {Folder: "a", Path: "x"}, {Folder: "a", Path: "/x/../.."}, {Folder: "a", Path: "/proc"}, {Folder: "a", Path: "/x/../proc/sys"}, {Folder: "a", Path: "/dev/shm"}, {Folder: "a", Path: "/sys"}, {Folder: "a", Path: "/x:rw"}, {Folder: "a", Path: "/x,exec"}, {Folder: "a", Path: "/x y"},
	} {
		if got, err := clean(m); err == nil {
			t.Errorf("%q passed as %q", m, got)
		}
	}
	if _, err := clean(Mount{Folder: "a", Path: "/x"}, Mount{Folder: "b", Path: "/x/"}); err == nil {
		t.Error("two folders at one place passed")
	}
}

func TestContainerSite(t *testing.T) {
	s := Site{ID: 1, Account: "ayse", Domain: "example.com", Kind: KindContainer, App: App{Version: "24", Env: map[string]string{"A": "b c"}}, Container: Container{Image: "nginx", Inside: 80, User: "me", Password: "x"}}
	if err := s.Clean(); err != nil || s.Container.Image != "docker.io/library/nginx:latest" || s.App.Version != "" || s.App.Env["A"] != "b c" {
		t.Fatal(err, s)
	}
	if !s.Kind.App() {
		t.Error("a container is a program of the customer")
	}
	for name, change := range map[string]func(*Site){
		"image":    func(s *Site) { s.Container.Image = "" },
		"port":     func(s *Site) { s.Container.Inside = 70000 },
		"minus":    func(s *Site) { s.Container.Inside = -1 },
		"user":     func(s *Site) { s.Container.User = "a:b" },
		"password": func(s *Site) { s.Container.Password = "a\nb" },
		"start":    func(s *Site) { s.App.Start = `sh -c "x` },
	} {
		x := s
		x.Container.Mounts = nil
		change(&x)
		if x.Clean() == nil {
			t.Errorf("%s: a wrong value passed", name)
		}
	}
	s.Kind = KindStatic
	if err := s.Clean(); err != nil || s.Container.Image != "" {
		t.Error("another kind keeps no container:", err, s.Container)
	}
}

func TestLogin(t *testing.T) {
	c := Container{Image: "ghcr.io/a/b:1", User: "me", Password: `p"w`}
	b, err := c.Login()
	var out struct {
		Auths map[string]struct{ Auth []byte }
	}
	if err != nil || json.Unmarshal(b, &out) != nil || string(out.Auths["ghcr.io"].Auth) != `me:p"w` {
		t.Error(string(b), err)
	}
	c.Password = ""
	if b, _ := c.Login(); b != nil {
		t.Error("a login without a password")
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string][]string{
		"": nil, "  server  /data ": {"server", "/data"}, `sh -c "echo \"a b\" 'c'"`: {"sh", "-c", `echo "a b" 'c'`}, `a '' b`: {"a", "", "b"}, `x\ y`: {"x y"}, `'a\b'`: {`a\b`}, `$HOME; id`: {"$HOME;", "id"},
	} {
		if got, err := Words("start", in); err != nil || !slices.Equal(got, want) {
			t.Errorf("Words(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{`"a`, `'a`, `a\`} {
		if _, err := Words("start", bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
}
