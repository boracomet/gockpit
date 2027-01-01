package tui

import (
	"context"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// crateFields say what runs in a container and what it keeps.
func crateFields(x core.Container) []field {
	folders, inside := []string{}, ""
	for _, m := range x.Mounts {
		folders = append(folders, m.String())
	}
	if x.Inside != 0 {
		inside = strconv.Itoa(x.Inside)
	}
	return []field{{key: "image", label: core.T("Name of the image", "İmajın adı"), value: x.Image, hint: core.T("nginx:1.29 or ghcr.io/owner/app", "nginx:1.29 ya da ghcr.io/sahibi/uygulama")},
		{key: "mounts", label: core.T("Folders that stay, with a comma between them", "Kalıcı klasörler, aralarında virgülle"), value: strings.Join(folders, ", "), hint: core.T("data:/var/lib/data, folder of the site and place in the container", "veri:/var/lib/data; sitenin klasörü ve kapsayıcıdaki yeri")},
		{key: "inside", label: core.T("Port in the container", "Kapsayıcıdaki port"), value: inside, hint: core.T("empty: the image says it itself", "boş: imaj kendisi söyler")}}
}

func newContainer(c *api.Client) action {
	return action{title: core.T("New container", "Yeni kapsayıcı"), fields: append([]field{{key: "domain", label: core.T("Domain", "Alan adı"), hint: core.T("example.com", "ornek.com")}}, crateFields(core.Container{})...),
		do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			folders, err := core.ParseMounts(strings.ReplaceAll(v["mounts"], ",", "\n"))
			if err != nil {
				return api.Done{}, err
			}
			n, _ := strconv.Atoi(v["inside"])
			return c.Post(ctx, "/sites", panel.NewSite{Domain: v["domain"], WWW: strings.Count(v["domain"], ".") == 1, Kind: core.KindContainer, Image: v["image"], Inside: n, Mounts: folders})
		}}
}

// containerActs are what somebody can do with a site that is a container.
func containerActs(c *api.Client, s panel.Site) []action {
	b, l := "/sites/"+itoa(s.ID), c.Locale
	vars := slices.Sorted(maps.Keys(s.App.Env))
	return []action{
		{title: core.T("What runs there", "Ne çalışıyor"), do: func(ctx context.Context, _ map[string]string) (api.Done, error) {
			var v struct{ State panel.State }
			if err := c.Get(ctx, b, &v); err != nil {
				return api.Done{}, err
			}
			r := v.State.Image
			if r == nil {
				return api.Done{Message: core.T("The image is not here yet.", "İmaj henüz burada değil.").In(l)}, nil
			}
			text := core.Tf("%s, version %s of %s, %s. Port in the container: %d.", "%s, sürüm %s (%s), %s. Kapsayıcıdaki port: %d.", r.Image, core.Short(r.Digest), when(r.At), size(r.Size), r.Inside).In(l)
			for _, x := range r.Beside {
				text += " " + x.Name + ": " + x.Image + "."
			}
			if len(r.Lost) > 0 {
				text += " " + core.Tf("This is gone after every start: %s. Give the container a folder of the site for it.", "Şunlar her başlatmada silinir: %s. Bunun için kapsayıcıya sitenin bir klasörünü verin.", strings.Join(r.Lost, ", ")).In(l)
			}
			return api.Done{Message: text}, nil
		}},
		{title: core.T("Containers from a compose file", "Compose dosyasından kapsayıcılar"), fields: []field{{key: "file", label: core.T("The file on this server", "Bu sunucudaki dosya"), hint: core.T("/home/me/docker-compose.yml", "/home/ben/docker-compose.yml")}, {key: "main", label: core.T("Which one do visitors reach?", "Ziyaretçiler hangisine ulaşsın?"), value: s.Container.Name, hint: core.T("only when several open a port", "yalnızca birden fazlası port açıyorsa")}, {key: "vars", label: core.T("Values it asks for, with a space between them", "İstediği değerler, aralarında boşlukla"), secret: true, hint: core.T("DB_PASSWORD=…", "DB_PASSWORD=…")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			raw, err := os.ReadFile(v["file"])
			if err != nil {
				return api.Done{}, err
			}
			vars := map[string]string{}
			for _, w := range strings.Fields(v["vars"]) {
				name, value, _ := strings.Cut(w, "=")
				vars[name] = value
			}
			return c.Post(ctx, b+"/compose", panel.ComposeFile{Compose: string(raw), Main: v["main"], Vars: vars})
		}},
		{title: core.T("Look for a newer version", "Yeni sürüm ara"), do: post(c, b+"/image", nil)},
		{title: core.T("Go back to the version before", "Önceki sürüme dön"), ask: core.T("The site goes back to the version it had before. Files in its folders stay as they are now.", "Site önceki sürümüne döner. Klasörlerindeki dosyalar şimdiki gibi kalır."), do: post(c, b+"/image", map[string]any{"back": true})},
		{title: core.T("Image and folders", "İmaj ve klasörler"), fields: crateFields(s.Container), do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			n, _ := strconv.Atoi(v["inside"])
			return c.Post(ctx, b, map[string]any{"container": map[string]any{"image": v["image"], "inside": n, "mounts": strings.Split(v["mounts"], ",")}})
		}},
		{title: core.T("Set a variable", "Değişken yaz"), fields: []field{{key: "name", label: core.T("Name", "Ad"), hint: core.Tf("there are: %s", "olanlar: %s", strings.Join(vars, ", "))}, {key: "value", label: core.T("Value", "Değer"), secret: true, hint: core.T("empty takes it away", "boş bırakmak siler")}}, do: func(ctx context.Context, v map[string]string) (api.Done, error) {
			env := maps.Clone(s.App.Env)
			if env == nil {
				env = map[string]string{}
			}
			if env[v["name"]] = v["value"]; v["value"] == "" {
				delete(env, v["name"])
			}
			return c.Post(ctx, b, map[string]any{"app": map[string]any{"env": env}})
		}},
	}
}
