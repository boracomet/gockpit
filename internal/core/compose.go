package core

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/token"
)

// Composed is what a compose file says, as far as a site can have it.
type Composed struct {
	Container Container         `json:"container"`
	Env       map[string]string `json:"env,omitempty"`
	Start     string            `json:"start,omitempty"`
	Main      string            `json:"main"`            // the service visitors reach
	Notes     []Text            `json:"notes,omitempty"` // what is different here
}

type service struct {
	Image       string `yaml:"image"`
	Build       any    `yaml:"build"`
	Command     any    `yaml:"command"`
	Entrypoint  any    `yaml:"entrypoint"`
	Environment any    `yaml:"environment"`
	EnvFile     any    `yaml:"env_file"`
	Ports       []any  `yaml:"ports"`
	Expose      []any  `yaml:"expose"`
	Volumes     []any  `yaml:"volumes"`
	DependsOn   any    `yaml:"depends_on"`
	Restart     string `yaml:"restart"`
	User        any    `yaml:"user"`
	Privileged  bool   `yaml:"privileged"`
	NetworkMode string `yaml:"network_mode"`
	CapAdd      any    `yaml:"cap_add"`
	Devices     any    `yaml:"devices"`
}

var reVar = regexp.MustCompile(`\$(?:\$|([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?+])([^{}]*))?\})`)

// Compose reads a compose file. main names the service visitors reach; empty: the one that opens a port. vars are the
// values the file asks for, as they would stand in a file called .env beside it.
func Compose(text, main string, vars map[string]string) (out Composed, err error) {
	bad := func(en, tr string, args ...any) error { return Bad("compose", Tf(en, tr, args...)) }
	if len(text) > 64<<10 {
		return out, bad("This file is too long.", "Bu dosya çok uzun.")
	}
	refs := 0 // a short file with names for its own parts can become endless
	for _, t := range lexer.Tokenize(text) {
		if t.Type == token.AliasType {
			refs++
		}
	}
	if refs > 40 {
		return out, bad("This file refers to its own parts too often.", "Bu dosya kendi bölümlerine çok fazla gönderme yapıyor.")
	}
	var file struct {
		Services map[string]service `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(text), &file); err != nil {
		line, _, _ := strings.Cut(err.Error(), "\n")
		return out, bad("This is not a compose file that can be read: %s", "Bu okunabilen bir compose dosyası değil: %s", line)
	}
	if len(file.Services) == 0 {
		return out, bad("There are no services in this file.", "Bu dosyada hiç servis yok.")
	}
	names := []string{}
	for n := range file.Services {
		names = append(names, n)
	}
	slices.Sort(names)
	note := func(en, tr string, args ...any) {
		if t := Tf(en, tr, args...); !slices.Contains(out.Notes, t) {
			out.Notes = append(out.Notes, t)
		}
	}

	missing := []string{}
	fill := func(s string) string {
		return reVar.ReplaceAllStringFunc(s, func(m string) string {
			if m == "$$" {
				return "$"
			}
			g := reVar.FindStringSubmatch(m)
			name := g[1] + g[2]
			v, set := vars[name]
			if strings.HasPrefix(g[3], ":") {
				set = set && v != ""
			}
			switch strings.TrimPrefix(g[3], ":") {
			case "-":
				if !set {
					return g[4]
				}
			case "+":
				if set {
					return g[4]
				}
				return ""
			}
			if !set && !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
			return v
		})
	}

	// Which one is the site?
	if main == "" {
		open := []string{}
		for _, n := range names {
			if len(file.Services[n].Ports) > 0 {
				open = append(open, n)
			}
		}
		switch {
		case len(open) == 1:
			main = open[0]
		case len(names) == 1:
			main = names[0]
		default:
			if len(open) == 0 {
				open = names
			}
			return out, Bad("main", Tf("Which of these do visitors reach: %s?", "Ziyaretçiler bunlardan hangisine ulaşır: %s?", strings.Join(open, ", ")))
		}
	}
	if _, ok := file.Services[main]; !ok {
		return out, Bad("main", Tf("There is no service %s in this file.", "Bu dosyada %s adında bir servis yok.", main))
	}
	out.Main = main
	if len(names) > 1 && main != "site" {
		out.Container.Name = main
	}

	order, err := inOrder(names, func(n string) []string { return keysOf(file.Services[n].DependsOn) })
	if err != nil {
		return out, err
	}
	for _, n := range order {
		v := file.Services[n]
		if v.Image == "" {
			return out, bad("%s has no image. Here only ready images run; nothing is built from a Dockerfile.", "%s için imaj yazmıyor. Burada yalnızca hazır imajlar çalışır, Dockerfile'dan derleme yapılmaz.", n)
		}
		if v.Entrypoint != nil {
			return out, bad("%s changes the entrypoint of its image, which cannot be done here.", "%s imajın entrypoint'ini değiştiriyor; bu burada yapılamaz.", n)
		}
		if r := fill(v.Restart); r == "no" && len(names) > 1 || strings.HasPrefix(r, "on-failure") && n != main {
			return out, bad("%s runs once and ends. Here every container has to stay.", "%s bir kez çalışıp bitiyor. Burada her kapsayıcı ayakta kalmalı.", n)
		}
		if v.EnvFile != nil {
			note("%s reads variables from a file of its own. Add them here by hand.", "%s değişkenlerini ayrı bir dosyadan okuyor. Onları buraya elle ekleyin.", n)
		}
		if v.Privileged || v.NetworkMode != "" || v.CapAdd != nil || v.Devices != nil {
			note("%s asks for more rights than a site can get. It goes without them, and may not work.", "%s bir sitenin alabileceğinden fazla yetki istiyor. Onlar olmadan çalışır, belki de çalışmaz.", n)
		}
		if v.User != nil {
			note("%s names a user to run as. The one of the image is used.", "%s hangi kullanıcıyla çalışacağını söylüyor. İmajın kendi kullanıcısı geçerli olur.", n)
		}
		x := Side{Name: n, Image: fill(v.Image), Env: map[string]string{}}
		if x.Start, err = commandOf(v.Command, fill); err != nil {
			return out, bad("The command of %s cannot be read.", "%s komutu okunamıyor.", n)
		}
		switch env := v.Environment.(type) {
		case nil:
		case map[string]any:
			for k, v := range env {
				if v == nil {
					x.Env[k] = fill("${" + k + "}")
				} else {
					x.Env[k] = fill(asText(v))
				}
			}
		case []any:
			for _, l := range env {
				k, v, ok := strings.Cut(asText(l), "=")
				if !ok {
					v = "${" + k + "}"
				}
				x.Env[k] = fill(v)
			}
		default:
			return out, bad("The variables of %s cannot be read.", "%s değişkenleri okunamıyor.", n)
		}
		for _, l := range v.Volumes {
			m, ok := mountOf(n, l, fill)
			switch {
			case !ok:
				return out, bad("A folder of %s cannot be read: %v", "%s için bir klasör okunamıyor: %v", n, l)
			case m.Folder == "":
				note("%s wants %s of the server. A site never gets that, so it is left out.", "%s sunucunun %s yolunu istiyor. Bir site bunu alamaz, o yüzden atlandı.", n, m.Path)
			default:
				x.Mounts = append(x.Mounts, m)
			}
		}
		if n != main {
			if len(v.Ports) > 0 {
				note("%s opens a port to the outside in this file. Here only the site itself reaches it.", "%s bu dosyada dışarıya port açıyor. Burada ona yalnızca sitenin kendisi ulaşır.", n)
			}
			out.Container.Beside = append(out.Container.Beside, x)
			continue
		}
		out.Container.Image, out.Container.Mounts, out.Env, out.Start = x.Image, x.Mounts, x.Env, x.Start
		for _, l := range append(slices.Clone(v.Ports), v.Expose...) {
			if p := insideOf(l, fill); p != 0 {
				out.Container.Inside = p
				break
			}
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return out, Bad("vars", Tf("The file asks for these values: %s. Write one NAME=value on each line.", "Dosya şu değerleri istiyor: %s. Her satıra bir AD=değer yazın.", strings.Join(missing, ", ")))
	}
	if err := out.Container.clean(); err != nil {
		return out, err
	}
	return out, cleanEnv(out.Env)
}

// asText is a value of the file as the shell would see it.
func asText(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// keysOf reads what can be written as a list or as names with settings.
func keysOf(v any) (out []string) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			out = append(out, asText(x))
		}
	case map[string]any:
		for k := range v {
			out = append(out, k)
		}
		slices.Sort(out)
	}
	return out
}

// inOrder puts everything behind what it needs.
func inOrder(names []string, needs func(string) []string) (out []string, err error) {
	at := map[string]int{} // 1: on the way, 2: done
	var visit func(string) error
	visit = func(n string) error {
		switch at[n] {
		case 1:
			return Bad("compose", Tf("%s waits for itself in this file.", "%s bu dosyada kendini bekliyor.", n))
		case 2:
			return nil
		}
		at[n] = 1
		for _, x := range needs(n) {
			if !slices.Contains(names, x) {
				return Bad("compose", Tf("%s needs %s, which is not in this file.", "%s için %s gerekiyor, ama bu dosyada yok.", n, x))
			}
			if err := visit(x); err != nil {
				return err
			}
		}
		at[n] = 2
		out = append(out, n)
		return nil
	}
	for _, n := range names {
		if err := visit(n); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func commandOf(v any, fill func(string) string) (string, error) {
	switch v := v.(type) {
	case nil:
		return "", nil
	case string:
		return strings.Join(strings.Fields(fill(v)), " "), nil
	case []any:
		words := []string{}
		for _, w := range v {
			words = append(words, Quote(fill(asText(w))))
		}
		return strings.Join(words, " "), nil
	}
	return "", ErrNotFound
}

// Quote writes a word so that Words reads it back.
func Quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t'\"\\") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// mountOf finds a folder of the site for a volume: one with a name lies below data, and one beside the file stays where it
// is. A place on the server has no folder.
func mountOf(name string, v any, fill func(string) string) (m Mount, ok bool) {
	from, to := "", ""
	switch v := v.(type) {
	case string:
		p := strings.Split(fill(v), ":")
		switch {
		case len(p) == 1:
			to = p[0]
		case len(p) <= 3:
			from, to = p[0], p[1]
			m.Read = len(p) == 3 && slices.Contains(strings.Split(p[2], ","), "ro")
		default:
			return m, false
		}
	case map[string]any:
		get := func(k string) string {
			if v[k] == nil {
				return ""
			}
			return fill(asText(v[k]))
		}
		from, to = get("source"), get("target")
		m.Read = v["read_only"] == true
	default:
		return m, false
	}
	if !strings.HasPrefix(to, "/") {
		return m, false
	}
	m.Path = path.Clean(to)
	switch {
	case from == "":
		m.Folder = "data/" + name + "-" + path.Base(m.Path)
	case strings.HasPrefix(from, "/"), strings.HasPrefix(from, "~"), strings.HasPrefix(path.Clean(from), ".."):
		return Mount{Path: from}, true
	case strings.HasPrefix(from, "."):
		m.Folder = path.Clean(from)
	default:
		m.Folder = "data/" + from
	}
	return m, true
}

// insideOf is the port in the container of an entry such as 8080:80, 127.0.0.1:8080:80/tcp or 80.
func insideOf(v any, fill func(string) string) int {
	if m, ok := v.(map[string]any); ok {
		v = m["target"]
	}
	s, proto, _ := strings.Cut(fill(asText(v)), "/")
	if proto == "udp" {
		return 0
	}
	n, _ := strconv.Atoi(s[strings.LastIndexByte(s, ':')+1:])
	return n
}

// ComposeText writes the containers of a site as a compose file, which Compose reads back.
func (s Site) ComposeText() string {
	if s.Kind != KindContainer {
		return ""
	}
	one := func(image, start string, env map[string]string, mounts Mounts) yaml.MapSlice {
		dollar := func(s string) string { return strings.ReplaceAll(s, "$", "$$") }
		out := yaml.MapSlice{{Key: "image", Value: image}}
		if words, err := Words("start", start); err == nil && len(words) > 0 {
			for i := range words {
				words[i] = dollar(words[i])
			}
			out = append(out, yaml.MapItem{Key: "command", Value: words})
		}
		if len(env) > 0 {
			all := yaml.MapSlice{}
			for _, k := range slices.Sorted(maps.Keys(env)) {
				all = append(all, yaml.MapItem{Key: k, Value: dollar(env[k])})
			}
			out = append(out, yaml.MapItem{Key: "environment", Value: all})
		}
		if len(mounts) > 0 {
			all := []string{}
			for _, m := range mounts {
				all = append(all, "./"+m.String())
			}
			out = append(out, yaml.MapItem{Key: "volumes", Value: all})
		}
		return out
	}
	main := "site"
	if s.Container.Name != "" {
		main = s.Container.Name
	}
	first := one(s.Container.Image, s.App.Start, s.App.Env, s.Container.Mounts)
	if s.Container.Inside != 0 {
		first = append(first, yaml.MapItem{Key: "ports", Value: []string{strconv.Itoa(s.Container.Inside)}})
	}
	services := yaml.MapSlice{{Key: main, Value: first}}
	for _, x := range s.Container.Beside {
		services = append(services, yaml.MapItem{Key: x.Name, Value: one(x.Image, x.Start, x.Env, x.Mounts)})
	}
	b, err := yaml.Marshal(yaml.MapSlice{{Key: "services", Value: services}})
	if err != nil {
		return ""
	}
	return string(b)
}
