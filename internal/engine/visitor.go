package engine

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/relay"
)

// When Cloudflare stands in front of a site, every request comes from its addresses and the visitor is named in a line
// of the request. The web servers believe that line only from Cloudflare's published networks and from the relay of a
// tunnel on this machine. One small file for each web server says so; everything else keeps using the visitor's address.

type cloudNetworks struct {
	Nets []string `json:"nets"`
	At   int64    `json:"at"`
}

// builtNets is the list as it was published on 2026-12-31. A newer one is fetched every week.
var builtNets = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
}

func cloudNets() []string {
	if n, err := load[cloudNetworks]("cloudflare", "networks"); err == nil && len(n.Nets) > 0 {
		return n.Nets
	}
	return builtNets
}

// readNets checks a published list. A list that would make us believe half of the internet is not taken.
func readNets(text string) ([]string, error) {
	out := []string{}
	for l := range strings.Lines(text) {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		p, err := netip.ParsePrefix(l)
		if err != nil {
			return nil, err
		}
		if a := p.Addr(); !a.IsGlobalUnicast() || a.IsPrivate() || a.Is4() && p.Bits() < 10 || a.Is6() && p.Bits() < 24 {
			return nil, fmt.Errorf("%s is no network of Cloudflare", p)
		}
		out = append(out, p.Masked().String())
	}
	if len(out) < 3 || len(out) > 200 {
		return nil, fmt.Errorf("%d networks", len(out))
	}
	return out, nil
}

// freshNets looks whether Cloudflare published other networks and tells the web servers.
func (e *Engine) freshNets(ctx context.Context) error {
	var all []string
	for _, v := range []string{"v4", "v6"} {
		raw, err := fetch(ctx, "https://www.cloudflare.com/ips-"+v, 64<<10)
		if err != nil {
			return err
		}
		n, err := readNets(string(raw))
		if err != nil {
			return away("https://www.cloudflare.com/ips-"+v, err)
		}
		all = append(all, n...)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	before, was := cloudNets(), exists(statePath("cloudflare", "networks"))
	if err := save("cloudflare", "networks", cloudNetworks{all, time.Now().Unix()}); err != nil {
		return err
	}
	if strings.Join(before, " ") == strings.Join(all, " ") {
		return nil
	}
	err := e.tellVisitors(ctx)
	if err != nil {
		if !was {
			_ = drop(statePath("cloudflare", "networks"))
		} else {
			_ = save("cloudflare", "networks", cloudNetworks{before, time.Now().Unix()})
		}
	}
	return err
}

// tellVisitors writes the small files again and lets the web servers read them.
func (e *Engine) tellVisitors(ctx context.Context) error {
	if !exists("/etc/nginx/conf.d/" + brand.Bin + ".conf") {
		return nil // not set up yet
	}
	st := &steps{changed: map[string]bool{}}
	err := visitorFiles(st)
	if err == nil {
		err = liteSpeedFiles(st, nil)
	}
	if err == nil && len(st.changed) == 0 {
		return nil
	}
	if err == nil {
		err = testWeb(ctx)
	}
	if err != nil {
		st.back()
		return err
	}
	return e.reloadWeb(ctx)
}

// keepNets fetches the list of networks once a week.
func (e *Engine) keepNets(ctx context.Context) {
	for wait := time.Minute; ; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = 24 * time.Hour
		if n, err := load[cloudNetworks]("cloudflare", "networks"); err == nil && time.Since(time.Unix(n.At, 0)) < 6*24*time.Hour {
			continue
		}
		if err := e.freshNets(ctx); err != nil {
			slog.Warn("the networks of Cloudflare stay as they are", "err", err)
		}
	}
}

// believed are all addresses that may name a visitor.
func believed() []string {
	if _, there := relayUID(); there {
		return append([]string{relay.Address}, cloudNets()...)
	}
	return cloudNets()
}

func visitorFiles(st *steps) error {
	var b strings.Builder
	b.WriteString("# Who a visitor is when Cloudflare stands in between. Written by the panel. Changes in this file are lost.\n")
	for _, n := range believed() {
		b.WriteString("set_real_ip_from " + n + ";\n")
	}
	b.WriteString("real_ip_header CF-Connecting-IP;\n# 1 for whoever came through Cloudflare, and for this server itself\ngeo $realip_remote_addr $panel_through {\n\tdefault 0;\n\t127.0.0.0/8 1;\n\t::1/128 1;\n")
	for _, n := range cloudNets() {
		b.WriteString("\t" + n + " 1;\n")
	}
	b.WriteString("}\n")
	if err := st.put(brand.Etc+"/nginx/visitor.conf", b.String(), 0o644); err != nil {
		return err
	}
	b.Reset()
	b.WriteString("# Who a visitor is when Cloudflare stands in between. Written by the panel. Changes in this file are lost.\nRemoteIPHeader CF-Connecting-IP\n")
	for _, n := range believed() {
		b.WriteString("RemoteIPTrustedProxy " + n + "\n")
	}
	for _, n := range append([]string{"127.0.0.0/8", "::1/128"}, cloudNets()...) {
		fmt.Fprintf(&b, "SetEnvIfExpr \"%%{CONN_REMOTE_ADDR} -ipmatch '%s'\" panel_through=1\n", n)
	}
	if err := os.MkdirAll(brand.Etc+"/apache", 0o755); err != nil {
		return err
	}
	if err := st.put(brand.Etc+"/apache/visitor.conf", b.String(), 0o644); err != nil {
		return err
	}
	if front() == "apache" {
		return apacheBase(st)
	}
	return nil
}

func (e *Engine) visitors() {
	add(e, "cloudflare.networks", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		err := e.freshNets(ctx)
		return cloudNetworks{Nets: cloudNets()}, err
	})
	add(e, "cloudflare.outside", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) { return seenAs(ctx) })
}

// OfCloudflare tells whether an address belongs to Cloudflare.
func OfCloudflare(address string) bool {
	a, err := netip.ParseAddr(address)
	return err == nil && slices.ContainsFunc(builtNets, func(n string) bool { return netip.MustParsePrefix(n).Contains(a.Unmap()) })
}

// seenAs asks Cloudflare which address this server has outside. Some clouds give one the server does not know itself.
func seenAs(ctx context.Context) (string, error) {
	raw, err := fetch(ctx, "https://www.cloudflare.com/cdn-cgi/trace", 4<<10)
	if err != nil {
		return "", err
	}
	for l := range strings.Lines(string(raw)) {
		if ip, ok := strings.CutPrefix(strings.TrimSpace(l), "ip="); ok {
			if a, err := netip.ParseAddr(ip); err == nil && a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() {
				return a.String(), nil
			}
		}
	}
	return "", nil
}
