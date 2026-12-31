// A browser with a terminal in it, for terminal.sh: it signs in as the page does and types what it is told.
//
//	PASSWORD=… tty login ali@lab.test                       prints the cookie
//	COOKIE=…   tty open /terminal/open STEP…                 types and reads, ends with 1 when something does not come
//	COOKIE=… PASSWORD=… tty root 1 STEP…                     the same as root of a server
//	COOKIE=… PASSWORD=… AT=panel.lab.test:8443 tty passkey 1 STEP…   as root with a passkey, which is gone again afterwards
//
// AT is the address in the browser, 127.0.0.1:8443 without it. A name leads to this computer.
//
// Steps: "want:TEXT" on the screen since the last step that typed, "type:TEXT" with \r \x03 and so on, "size:80x24",
// "sleep:2", "over:TEXT" waits until the panel ends it and says why, "drop" breaks the connection without a word.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/coder/websocket"
)

var base = "127.0.0.1:8443"

var web = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: dial}, Timeout: 30 * time.Second} //nolint:gosec // the own server of a test, before it has a certificate

func dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, _ := net.SplitHostPort(addr)
	if _, err := netip.ParseAddr(host); err != nil {
		addr = "127.0.0.1:" + port
	}
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}

func post(path string, in any) (*http.Response, []byte) {
	b, _ := json.Marshal(in)
	return call(http.MethodPost, path, b)
}

func call(method, path string, b []byte) (*http.Response, []byte) {
	req, _ := http.NewRequest(method, "https://"+base+path, bytes.NewReader(b))
	req.Header = header()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := web.Do(req)
	if err != nil {
		fail("%v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		fail("%s: %d %s", path, res.StatusCode, raw)
	}
	return res, raw
}

func header() http.Header {
	origin := os.Getenv("ORIGIN")
	if origin == "" {
		origin = "https://" + base
	}
	h := http.Header{"Origin": {origin}, "Accept-Language": {"en"}}
	if c := os.Getenv("COOKIE"); c != "" {
		h.Set("Cookie", c)
	}
	if t := os.Getenv("TOKEN"); t != "" {
		h.Set("Authorization", "Bearer "+t)
	}
	return h
}

func main() {
	if len(os.Args) < 3 {
		fail("tty login EMAIL | open PATH STEP… | root SERVER STEP… | passkey SERVER STEP…")
	}
	if at := os.Getenv("AT"); at != "" {
		base = at
	}
	at, word := os.Args[2], ""
	switch os.Args[1] {
	case "login":
		res, _ := post("/login", map[string]string{"email": at, "password": os.Getenv("PASSWORD")})
		for _, c := range res.Cookies() {
			if c.Value != "" { // others are only taken away
				fmt.Println(c.Name + "=" + c.Value)
			}
		}
		return
	case "root", "passkey":
		var raw []byte
		if os.Args[1] == "passkey" {
			raw = byPasskey(at)
		} else {
			_, raw = post("/servers/"+at+"/terminal", map[string]string{"password": os.Getenv("PASSWORD")})
		}
		var out struct{ Data struct{ Word string } }
		_ = json.Unmarshal(raw, &out)
		at, word = "/servers/"+at+"/terminal/open", out.Data.Word
	}
	ctx := context.Background()
	w, res, err := websocket.Dial(ctx, "wss://"+base+at, &websocket.DialOptions{HTTPClient: web, HTTPHeader: header()})
	if err != nil {
		if res != nil {
			fail("refused with %d", res.StatusCode)
		}
		fail("%v", err)
	}
	w.SetReadLimit(1 << 20)
	tell := func(v any) {
		b, _ := json.Marshal(v)
		_ = w.Write(ctx, websocket.MessageText, b)
	}
	tell(map[string]any{"cols": 80, "rows": 24, "word": word})

	got, end := make(chan []byte, 1000), make(chan string, 1)
	go func() {
		defer close(got)
		for {
			kind, b, err := w.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				tell(map[string]int{"took": len(b)})
				got <- b
				continue
			}
			var m struct{ End string }
			_ = json.Unmarshal(b, &m)
			if m.End != "" {
				end <- m.End
			}
		}
	}()
	seen := ""
	wait := func(text string, long time.Duration) bool {
		late := time.After(long)
		for {
			if text != "" && strings.Contains(ansi.Strip(seen), text) {
				return true
			}
			select {
			case b, ok := <-got:
				if !ok {
					return false
				}
				seen += string(b)
			case <-late:
				return false
			}
		}
	}
	for _, step := range os.Args[3:] {
		do, arg, _ := strings.Cut(step, ":")
		switch do {
		case "want":
			if !wait(arg, 20*time.Second) {
				why := ""
				select {
				case why = <-end:
				default:
				}
				fail("%q did not come, %s\n%s", arg, why, ansi.Strip(seen))
			}
		case "type":
			text, err := strconv.Unquote(`"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`)
			if err != nil {
				fail("%s: %v", arg, err)
			}
			seen = ""
			_ = w.Write(ctx, websocket.MessageBinary, []byte(text))
		case "size":
			c, r, _ := strings.Cut(arg, "x")
			cols, _ := strconv.Atoi(c)
			rows, _ := strconv.Atoi(r)
			seen = ""
			tell(map[string]int{"cols": cols, "rows": rows})
		case "sleep":
			n, _ := strconv.ParseFloat(arg, 64)
			wait("", time.Duration(n*float64(time.Second)))
		case "over":
			go wait("", time.Minute)
			select {
			case why := <-end:
				if !strings.Contains(why, arg) {
					fail("it ended with %q", why)
				}
			case <-time.After(20 * time.Second):
				fail("it did not end")
			}
		case "drop":
			_ = w.CloseNow()
			return
		default:
			fail("what is %s", step)
		}
	}
	fmt.Println(strings.TrimSpace(ansi.Strip(seen)))
	_ = w.Close(websocket.StatusNormalClosure, "")
}
