// A small visitor that speaks nothing but HTTP/3, for scripts/lab/http3.sh. The curl of most systems cannot.
//
//	http3 [-to ADDRESS] [-from ADDRESS] [-u NAME:PASSWORD] [-d TEXT] [-n COUNT] [-early] NAME PATH [HEADER: VALUE…]
//
// It prints the number of the answer, the protocol, the headers and the page. "none" means nobody answered.
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

func main() {
	to, from := flag.String("to", "127.0.0.1", ""), flag.String("from", "", "")
	who, data := flag.String("u", "", ""), flag.String("d", "", "")
	n, early := flag.Int("n", 1, "how many times, each with a new connection"), flag.Bool("early", false, "say whether the server offers to take data with the first packet")
	flag.Parse()
	name, path := flag.Arg(0), flag.Arg(1)
	bad := 0
	for i := range *n {
		if err := ask(*to, *from, name, path, *who, *data, flag.Args()[2:], *n == 1, *early); err != nil {
			if bad++; i == 0 || *n == 1 {
				fmt.Println("none", err)
			}
		}
	}
	if *n > 1 {
		fmt.Println(*n-bad, "answers,", bad, "missing")
	}
	if bad > 0 {
		os.Exit(1)
	}
}

func ask(to, from, name, path, who, data string, headers []string, show, early bool) error {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	local := &net.UDPAddr{IP: net.ParseIP(from)}
	c, err := net.ListenUDP("udp", local)
	if err != nil {
		return err
	}
	defer c.Close()
	tr := &quic.Transport{Conn: c}
	defer tr.Close()
	conf := &tls.Config{InsecureSkipVerify: true, ServerName: name, NextProtos: []string{"h3"}, ClientSessionCache: tls.NewLRUClientSessionCache(4)}
	var used *quic.Conn
	h := &http3.Transport{TLSClientConfig: conf, Dial: func(ctx context.Context, _ string, t *tls.Config, q *quic.Config) (*quic.Conn, error) {
		var err error
		used, err = tr.DialEarly(ctx, &net.UDPAddr{IP: net.ParseIP(to), Port: 443}, t, q)
		return used, err
	}}
	defer h.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+name+path, nil)
	if err != nil {
		return err
	}
	if data != "" {
		req.Method, req.Body, req.ContentLength = http.MethodPost, io.NopCloser(strings.NewReader(data)), int64(len(data)) // browsers say how long a form is
	}
	if u, p, ok := strings.Cut(who, ":"); ok {
		req.SetBasicAuth(u, p)
	}
	for _, l := range headers {
		k, v, _ := strings.Cut(l, ": ")
		req.Header.Set(k, v)
	}
	res, err := h.RoundTrip(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || !show {
		return err
	}
	fmt.Println(res.StatusCode, res.Proto)
	if early { // a second visit, with the ticket of the first when there was one
		_ = h.Close()
		time.Sleep(100 * time.Millisecond)
		again, err := tr.DialEarly(ctx, &net.UDPAddr{IP: net.ParseIP(to), Port: 443}, conf, &quic.Config{})
		if err != nil {
			return err
		}
		<-again.HandshakeComplete()
		s := again.ConnectionState()
		fmt.Println("resumed:", s.TLS.DidResume, "early:", s.Used0RTT)
		return again.CloseWithError(0x100, "")
	}
	_ = res.Header.Write(os.Stdout)
	fmt.Printf("bytes: %d\n\n", len(b))
	_, err = os.Stdout.Write(b)
	return err
}
