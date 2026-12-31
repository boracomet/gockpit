package main

import (
	"bufio"
	"maps"
	"os"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// variables reads --env NAME=VALUE, as often as it is there. An empty value takes a variable away.
func variables(c *cmd, old map[string]string) (map[string]string, error) {
	m := maps.Clone(old)
	if m == nil {
		m = map[string]string{}
	}
	for _, l := range c.every["env"] {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return nil, say("Write NAME=value. An empty value takes the line away.", "AD=değer yazın. Boş değer satırı kaldırır.")
		}
		if m[strings.TrimSpace(k)] = v; v == "" {
			delete(m, strings.TrimSpace(k))
		}
	}
	return m, nil
}

// container reads what the command line says about a container. Nothing of it was said when said is false.
func container(c *cmd) (x core.Container, said bool, err error) {
	for _, k := range []string{"image", "inside", "mount", "data", "registry-user", "registry-password"} {
		said = said || c.on(k)
	}
	x = core.Container{Image: c.get("image"), Data: c.on("data") && c.get("data") != "off", User: c.get("registry-user"), Password: c.get("registry-password")}
	if c.on("inside") {
		if x.Inside, err = strconv.Atoi(c.get("inside")); err != nil {
			return x, said, say("--inside: a number, please", "--inside: bir sayı yazın")
		}
	}
	if m := c.every["mount"]; len(m) > 0 && m[0] != "off" {
		if x.Mounts, err = core.ParseMounts(strings.Join(m, "\n")); err != nil {
			return x, said, err
		}
	}
	if x.Password == "-" { // what stands in a command is seen by others on the same server
		x.Password, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		x.Password = strings.TrimRight(x.Password, "\r\n")
	}
	return x, said, nil
}

// containerSet are the changes for a container, by the names the panel reads.
func containerSet(c *cmd) (map[string]any, error) {
	x, said, err := container(c)
	if err != nil || !said {
		return nil, err
	}
	m := map[string]any{}
	for flag, v := range map[string]struct {
		key string
		val any
	}{"image": {"image", x.Image}, "inside": {"inside", x.Inside}, "mount": {"mounts", x.Mounts.String()}, "data": {"data", x.Data}, "registry-user": {"user", x.User}, "registry-password": {"password", x.Password}} {
		if c.on(flag) {
			m[v.key] = v.val
		}
	}
	return m, nil
}

func containerRows(s panel.Site, r *core.Running) (rows [][]string) {
	if s.Kind != core.KindContainer {
		return nil
	}
	rows = append(rows, []string{tr("image", "imaj"), s.Container.Image})
	for i, m := range s.Container.Mounts {
		rows = append(rows, []string{map[bool]string{true: tr("folders", "klasörler")}[i == 0], m.String()})
	}
	if r == nil {
		return append(rows, []string{"▲", tr("the image is not here yet", "imaj henüz burada değil")})
	}
	rows = append(rows, []string{tr("version", "sürüm"), core.Short(r.Digest) + ", " + when(r.At) + ", " + size(r.Size)}, []string{tr("port in the container", "kapsayıcıdaki port"), strconv.Itoa(r.Inside)})
	if r.Before != "" {
		rows = append(rows, []string{tr("version before", "önceki sürüm"), core.Short(r.Before)})
	}
	if len(r.Lost) > 0 {
		rows = append(rows, []string{"▲", tr("gone after every start, because no folder of the site stands behind it: ", "arkasında sitenin bir klasörü olmadığı için her başlatmada silinir: ") + strings.Join(r.Lost, ", ")})
	}
	return rows
}

func siteUpdate(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/image", map[string]any{"back": c.on("back")}))
}
