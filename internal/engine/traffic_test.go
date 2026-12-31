package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/peek"
)

func TestTraffic(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "access.log")
	day := time.Now().Format(time.DateOnly)
	line := func(request string, size int) string {
		return fmt.Sprintf("192.0.2.1 - - [%sT10:00:00+0000] \"%s\" 200 %d \"-\" \"a browser\" 0.1\n", day, request, size)
	}
	add := func(text string) {
		t.Helper()
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = f.WriteString(text)
			f.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	is := func(what string, hits, size int64) {
		t.Helper()
		c, err := count(dir)
		if err != nil {
			t.Fatal(what, err)
		}
		if got := c.Days[day]; got != [2]int64{hits, size} {
			t.Fatalf("%s: %v, want %d requests and %d bytes", what, got, hits, size)
		}
	}
	is("no log yet", 0, 0)
	add(line("GET / HTTP/2.0", 100))
	is("one", 1, 100)
	is("the same again", 1, 100)
	half := line("GET /half HTTP/2.0", 50)
	add(half[:40])
	is("half a line", 1, 100)
	add(half[40:])
	is("the other half", 2, 150)
	long := line("GET /"+strings.Repeat("x", 200<<10)+" HTTP/1.1", 7)
	add(long[:150<<10])
	is("a very long line that is not at its end", 2, 150)
	add(long[150<<10:])
	is("a very long line", 3, 150) // its size stands too far back, but it was a visit
	add(line(`GET /x\" 200 999999999 \"y HTTP/1.1`, 3) + line(`GET /x\x22 200 999999999 \x22y HTTP/1.1`, 3) + "rubbish\n[] \"\n")
	is("a request that would like to be large", 5, 156)

	own := strings.Replace(line("GET / HTTP/1.1", 5000), "a browser", peek.Agent, 1)
	add(strings.Replace(own, "192.0.2.1", "127.0.0.1", 1))
	is("the panel looked itself", 5, 156)
	add(own)
	is("somebody uses its name", 6, 5156)

	// logrotate copies the log and empties it. What came after the last look is only in the copy.
	add(line("GET /late HTTP/2.0", 1000))
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log+".1", raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(log, 0); err != nil {
		t.Fatal(err)
	}
	add(line("GET /new HTTP/2.0", 20))
	is("after turning the log", 8, 6176)
	is("after turning the log, again", 8, 6176)
	// Turned again, and the new log is already longer than the old one was.
	if err := os.WriteFile(log+".1", []byte(line("GET /new HTTP/2.0", 20)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(log, 0); err != nil {
		t.Fatal(err)
	}
	add(line("GET /third HTTP/2.0", 1) + line("GET /fourth HTTP/2.0", 1))
	is("a longer log", 10, 6178)
}

func TestVisit(t *testing.T) {
	v, ok := visitOf([]byte(`2001:db8::7 - ali [2026-12-31T15:06:17+0000] "GET /q\"%20x?a=1 HTTP/2" 404 21 "https://re\"f.example/a" "ag\"ent" 0` + "\n"))
	if !ok || v.ip != "2001:db8::7" || v.day != "2026-12-31" || string(v.request) != `GET /q\"%20x?a=1 HTTP/2` || v.status != "404" || v.bytes != 21 || string(v.from) != `https://re\"f.example/a` || string(v.agent) != `ag\"ent` {
		t.Errorf("%+v %q %q %q", v, v.request, v.from, v.agent)
	}
	for _, l := range []string{"", "\n", "[", `] "`, `[] "`, `x [2026] "GET`, strings.Repeat(`[`, 40) + `] "`} {
		if v, ok := visitOf([]byte(l)); ok {
			t.Errorf("%q is no visit: %+v", l, v)
		}
	}
}
