package core

import (
	"encoding/json"
	"strings"
	"testing"
)

const shopFile = `
x-common: &common
  restart: unless-stopped
services:
  app:
    <<: *common
    image: ghcr.io/owner/shop:2
    depends_on:
      db: {condition: service_healthy}
      cache: {condition: service_started}
    ports: ["127.0.0.1:8080:3000"]
    environment:
      DB_HOST: db
      DB_PASSWORD: ${DB_PASSWORD}
      DEBUG: false
      SIZE: 10
      LEVEL: ${LEVEL:-info}
      PRICE: 5$$
    volumes: ["./uploads:/app/uploads", "/var/run/docker.sock:/var/run/docker.sock:ro"]
    command: ["node", "a b.js", "it's"]
  db:
    <<: *common
    image: mariadb:11
    environment:
      - MARIADB_PASSWORD=${DB_PASSWORD}
    volumes: ["db:/var/lib/mysql"]
  cache:
    image: redis:7
    ports: ["6379:6379"]
    command: redis-server --save ""
    volumes:
      - {type: volume, source: cache, target: /data, read_only: true}
volumes: {db: {}, cache: {}}
`

func TestCompose(t *testing.T) {
	_, err := Compose(shopFile, "", nil)
	if err == nil || AsError(err).Field != "main" || !strings.Contains(err.Error(), "app, cache") {
		t.Fatalf("two open ports: %v", err)
	}
	_, err = Compose(shopFile, "app", nil)
	if err == nil || AsError(err).Field != "vars" || !strings.Contains(err.Error(), "DB_PASSWORD") || strings.Contains(err.Error(), "LEVEL") {
		t.Fatalf("a missing value: %v", err)
	}
	c, err := Compose(shopFile, "app", map[string]string{"DB_PASSWORD": "x y"})
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"DB_HOST": "db", "DB_PASSWORD": "x y", "DEBUG": "false", "SIZE": "10", "LEVEL": "info", "PRICE": "5$"} {
		if c.Env[k] != want {
			t.Errorf("%s = %q, want %q", k, c.Env[k], want)
		}
	}
	if c.Container.Inside != 3000 || c.Container.Mounts.String() != "uploads:/app/uploads" {
		t.Errorf("the first one: %+v", c.Container)
	}
	if w, err := Words("x", c.Start); err != nil || strings.Join(w, "|") != "node|a b.js|it's" {
		t.Errorf("command: %q %v", w, err)
	}
	if len(c.Container.Beside) != 2 || c.Container.Beside[0].Name != "cache" || c.Container.Beside[1].Name != "db" {
		t.Fatalf("beside: %+v", c.Container.Beside)
	}
	cache, db := c.Container.Beside[0], c.Container.Beside[1]
	if cache.Mounts.String() != "data/cache:/data:ro" || db.Mounts.String() != "data/db:/var/lib/mysql" || db.Env["MARIADB_PASSWORD"] != "x y" || db.Image != "docker.io/library/mariadb:11" {
		t.Errorf("beside: %+v %+v", cache, db)
	}
	if w, err := Words("x", cache.Start); err != nil || len(w) != 3 || w[2] != "" {
		t.Errorf("an empty word: %q %v", w, err)
	}
	if len(c.Notes) != 2 {
		t.Errorf("notes: %v", c.Notes)
	}
}

func TestComposeRefuses(t *testing.T) {
	many := "services:\n"
	for _, n := range strings.Split("abcdefgh", "") {
		many += "  " + n + ": {image: x}\n"
	}
	for name, in := range map[string]string{
		"nothing":    "",
		"no yaml":    "services: [",
		"no list":    "services: hello",
		"build":      "services: {a: {build: .}}",
		"entrypoint": "services: {a: {image: x, entrypoint: sh}}",
		"circle":     "services: {a: {image: x, ports: [80], depends_on: [b]}, b: {image: x, depends_on: [a]}}",
		"unknown":    "services: {a: {image: x, depends_on: [b]}}",
		"once":       "services: {a: {image: x, ports: [80]}, b: {image: x, restart: 'no'}}",
		"name":       "services: {a: {image: x, ports: [80]}, 'b --privileged': {image: x}}",
		"option":     "services: {a: {image: --privileged}}",
		"hidden":     "services: {a: {image: x, volumes: ['./.home:/x']}}",
		"all":        "services: {a: {image: x, volumes: ['.:/x']}}",
		"lines":      "services: {a: {image: x, environment: {A: \"b\\nc\"}}}",
		"too many":   many + "  z: {image: x, ports: [80]}\n",
		"aliases":    "a: &a [x]\nb: [" + strings.Repeat("*a, ", 50) + "]\nservices: {a: {image: x}}",
	} {
		if c, err := Compose(in, "", nil); err == nil {
			t.Errorf("%s was taken: %+v", name, c)
		}
	}
	// What leads out of the site is left out and said.
	for _, v := range []string{"/etc:/x", "../other:/x", "~/x:/x", "./a/../../b:/x"} {
		c, err := Compose("services: {a: {image: x, volumes: ['"+v+"']}}", "", nil)
		if err != nil || len(c.Container.Mounts) != 0 || len(c.Notes) != 1 {
			t.Errorf("%s: %+v %v", v, c, err)
		}
	}
}

func TestComposeText(t *testing.T) {
	c, err := Compose(shopFile, "app", map[string]string{"DB_PASSWORD": "a$b: \"c\" #d"})
	if err != nil {
		t.Fatal(err)
	}
	s := Site{Kind: KindContainer, Container: c.Container, App: App{Env: c.Env, Start: c.Start}}
	text := s.ComposeText()
	again, err := Compose(text, "app", nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	again.Notes, c.Notes = nil, nil
	a, _ := json.Marshal(c)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Errorf("it does not stay the same:\n%s\n%s\n%s", a, b, text)
	}
}
