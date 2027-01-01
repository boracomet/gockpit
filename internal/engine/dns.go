package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/dns"

	"golang.org/x/net/dns/dnsmessage"
)

type Names struct {
	Names []string `json:"names"`
}

// A Peer is another name server: one that gets copies of the zones here, or the one copies come from.
type Peer struct {
	Name   string   `json:"name"`   // of the key both know
	Secret string   `json:"secret"` // of the key (hmac-sha256); empty when the other one is only known by its address
	Addrs  []string `json:"addrs"`
}

// Zones is all the DNS of one server.
type Zones struct {
	Zones   []core.Zone `json:"zones"`
	Seconds []Peer      `json:"seconds"` // who gets copies
}

// Copies are the zones a server answers for as a second one.
type Copies struct {
	Key  Peer     `json:"key"`
	From []Origin `json:"from"`
}

type Origin struct {
	Addrs []string `json:"addrs"`
	Zones []string `json:"zones"`
}

func (e *Engine) dns() {
	add(e, "dns.apply", func(ctx context.Context, in Zones, _ func(string)) (any, error) {
		look := behind.look(ctx, in.Zones) // before the lock: other servers may be slow
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, applyDNS(ctx, in, look)
	})
	add(e, "dns.second", func(ctx context.Context, in Copies, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, applySecond(ctx, in)
	})
	// A second server that was away has missed the word about a change and would only ask again in hours.
	add(e, "dns.notify", func(ctx context.Context, in Names, _ func(string)) (any, error) {
		for _, n := range in.Names[:min(len(in.Names), 200)] {
			d, err := core.Domain("name", n)
			if err != nil {
				return nil, err
			}
			if err := run(ctx, "rndc", "notify", d); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	add(e, "dns.ds", func(ctx context.Context, in Named, _ func(string)) (any, error) {
		d, err := core.Domain("name", in.Name)
		if err != nil {
			return nil, err
		}
		keys, _ := filepath.Glob(bindCache + "/K" + d + ".+*.key")
		out := []string{}
		for _, k := range keys {
			if s, err := output(ctx, "dnssec-dsfromkey", "-2", k); err == nil && s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	})
}

const (
	zoneDir   = "/var/lib/bind/panel"
	copyDir   = "/var/lib/bind/second"
	zoneConf  = "/etc/bind/panel.conf"
	zoneKeys  = "/etc/bind/panel.keys"
	copyConf  = "/etc/bind/panel-second.conf"
	copyKeys  = "/etc/bind/panel-second.keys"
	localConf = "/etc/bind/named.conf.local"
	bindCache = "/var/cache/bind" // the keys of the signed domains are here, and each file has the name of one
	written   = "// Written by the panel. Changes in this file are lost.\n"
)

var noDNS = core.Conflict(core.T("DNS is not installed on this server.", "Bu sunucuda DNS kurulu değil."))

func applyDNS(ctx context.Context, in Zones, look func(name string) ([]netip.Addr, bool)) error {
	if !exists("/usr/sbin/named") {
		return noDNS
	}
	if err := os.MkdirAll(zoneDir, 0o750); err != nil {
		return err
	}
	keys, err := peerKeys(in.Seconds)
	if err != nil {
		return err
	}
	st := &steps{changed: map[string]bool{}}
	was, _ := os.ReadFile(zoneConf)
	keep, names, plain := []string{}, []string{}, []string{}
	for _, z := range in.Zones {
		name, err := core.Domain("name", z.Name)
		if err != nil {
			st.back()
			return err
		}
		path := zoneDir + "/" + name + ".db"
		old, _ := os.ReadFile(path)
		last := lastBehind(string(old))
		text, err := dns.File(z, func(to string) []netip.Addr {
			if a, ok := look(to); ok {
				return a
			}
			return last[to] // nobody answered just now: what was right five minutes ago is better than nothing
		})
		if err != nil {
			st.back()
			return err
		}
		keep, names = append(keep, path), append(names, name)
		// The serial only moves when something changed. Without its signatures a zone begins again at the number of the
		// file, which is behind the one the second servers know, and what BIND kept beside the file fits no more: it would
		// refuse the zone.
		bare := !z.DNSSEC && (signed(string(was), name) || slices.ContainsFunc(beside(path), exists))
		if bare {
			plain = append(plain, beside(path)...)
		}
		if reSerial.ReplaceAllString(string(old), dns.Serial) == text && !bare {
			continue
		}
		next := nextSerial(string(old), time.Now())
		if bare {
			// BIND counts on its own while it signs, and a second server takes nothing with a lower number than it has.
			next = max(next, servedSerial(ctx, "127.0.0.1:53", name)+1)
		}
		if err := st.put(path, strings.Replace(text, dns.Serial, strconv.FormatInt(next, 10)+" ; serial", 1), 0o644); err != nil {
			st.back()
			return err
		}
		if err := run(ctx, "named-checkzone", "-q", name, path); err != nil {
			said, _ := output(ctx, "named-checkzone", name, path)
			st.back()
			return core.Bad("records", core.Tf("The records of %s do not fit together: %s", "%s kayıtları birbirine uymuyor: %s", name, said))
		}
	}
	if keys != "" {
		if err := putKeys(st, zoneKeys, keys); err != nil {
			st.back()
			return err
		}
	}
	if err := st.putFor(zoneConf, zoneConfig(in, names), 0o640, groupOf("bind")); err != nil {
		st.back()
		return err
	}
	if err := run(ctx, "named-checkconf"); err != nil {
		st.back()
		return err
	}
	if keys == "" {
		if err := drop(zoneKeys); err != nil {
			return err
		}
	}
	if err := errors.Join(drop(plain...), tidyZones(zoneDir, keep)); err != nil {
		return err
	}
	return reloadDNS(ctx, len(st.changed) > 0)
}

// beside are the files BIND keeps next to the one of a zone.
func beside(path string) []string {
	return []string{path + ".signed", path + ".signed.jnl", path + ".jbk", path + ".jnl"}
}

func reloadDNS(ctx context.Context, changed bool) error {
	if !changed {
		if state, _ := output(ctx, "systemctl", "is-active", "named.service"); state == "active" {
			return nil
		}
	}
	return systemctl(ctx, "reload-or-restart", "named.service")
}

// tidyZones removes the files of zones that are gone and gives the folder to BIND, which writes signatures and copies
// next to the zone files. Nobody else on the server has to know what is in them.
func tidyZones(dir string, keep []string) error {
	all, _ := filepath.Glob(dir + "/*.db")
	for _, f := range all {
		if !slices.Contains(keep, f) {
			if err := drop(append(beside(f), f)...); err != nil {
				return err
			}
		}
	}
	u, err := user.Lookup("bind")
	if err != nil {
		return nil
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return errors.Join(os.Chown(dir, uid, gid), os.Chmod(dir, 0o750), os.Chmod(bindCache, 0o770))
}

var (
	reSerial = regexp.MustCompile(`[0-9]+ ; serial`)
	reKey    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,60}$`)
	reSecret = regexp.MustCompile(`^[A-Za-z0-9+/]{43}=$`)
)

// nextSerial is the time, or one more than before when two changes come in the same second.
func nextSerial(old string, now time.Time) int64 {
	n, _ := strconv.ParseInt(strings.TrimSuffix(reSerial.FindString(old), " ; serial"), 10, 64)
	return max(now.Unix(), n+1)
}

// servedSerial is the version of a zone the name server at addr gives out, 0 when it does not say.
func servedSerial(ctx context.Context, addr, name string) int64 {
	host, err := dnsmessage.NewName(name + ".")
	if err != nil {
		return 0
	}
	id := uint16(rand.Uint32())
	ask := dnsmessage.Message{Header: dnsmessage.Header{ID: id}, Questions: []dnsmessage.Question{{Name: host, Type: dnsmessage.TypeSOA, Class: dnsmessage.ClassINET}}}
	raw, err := ask.Pack()
	if err != nil {
		return 0
	}
	c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "udp", addr)
	if err != nil {
		return 0
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(raw); err != nil {
		return 0
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	var said dnsmessage.Message
	if err != nil || said.Unpack(buf[:n]) != nil || said.ID != id {
		return 0
	}
	for _, a := range said.Answers {
		if soa, ok := a.Body.(*dnsmessage.SOAResource); ok && strings.EqualFold(a.Header.Name.String(), host.String()) {
			return int64(soa.Serial)
		}
	}
	return 0
}

// signed tells whether a zone had signatures so far.
func signed(conf, name string) bool {
	for l := range strings.Lines(conf) {
		if strings.HasPrefix(l, fmt.Sprintf("zone %q ", name)) {
			return strings.Contains(l, "dnssec-policy")
		}
	}
	return false
}

func zoneConfig(in Zones, names []string) string {
	var b strings.Builder
	b.WriteString(written)
	if slices.ContainsFunc(in.Seconds, func(p Peer) bool { return p.Secret != "" }) {
		fmt.Fprintf(&b, "include %q;\n", zoneKeys)
	}
	may, tell := "none; ", ""
	if len(in.Seconds) > 0 {
		may = ""
		for _, p := range in.Seconds {
			with := ""
			if p.Secret != "" {
				may += fmt.Sprintf("key %q; ", p.Name)
				with = fmt.Sprintf(" key %q", p.Name)
			}
			for _, a := range p.Addrs {
				if p.Secret == "" {
					may += a + "; "
				}
				tell += a + with + "; "
			}
		}
		tell = " notify explicit; also-notify { " + tell + "};"
	}
	for i, z := range in.Zones {
		fmt.Fprintf(&b, "zone %q { type primary; file %q; allow-transfer { %s};%s", names[i], zoneDir+"/"+names[i]+".db", may, tell)
		if z.DNSSEC {
			b.WriteString(" dnssec-policy default; inline-signing yes;")
		}
		b.WriteString(" };\n")
	}
	return b.String()
}

// peerKeys checks the other name servers and writes their keys.
func peerKeys(all []Peer) (string, error) {
	var b strings.Builder
	for _, p := range all {
		if len(p.Addrs) == 0 || len(p.Addrs) > 16 {
			return "", core.Bad("address", core.T("The other name server has no address.", "Diğer ad sunucusunun adresi yok."))
		}
		for _, a := range p.Addrs {
			if x, err := netip.ParseAddr(a); err != nil || x.Zone() != "" || x.String() != a {
				return "", core.Bad("address", core.Tf("%q is not an IP address.", "%q bir IP adresi değil.", a))
			}
		}
		if p.Secret == "" {
			continue
		}
		if !reKey.MatchString(p.Name) || !reSecret.MatchString(p.Secret) {
			return "", core.Bad("key", core.T("The key is not right.", "Anahtar doğru değil."))
		}
		fmt.Fprintf(&b, "key %q { algorithm hmac-sha256; secret %q; };\n", p.Name, p.Secret)
	}
	return b.String(), nil
}

// putKeys writes a file only root and BIND can read.
func putKeys(st *steps, path, text string) error {
	return st.putFor(path, "// Written by the panel. Keep it secret.\n"+text, 0o640, groupOf("bind"))
}

// applySecond makes this server answer for zones it gets from others.
func applySecond(ctx context.Context, in Copies) error {
	if !exists("/usr/sbin/named") {
		return noDNS
	}
	st := &steps{changed: map[string]bool{}}
	var conf strings.Builder
	keep := []string{}
	if len(in.From) > 0 {
		conf.WriteString(written)
		fmt.Fprintf(&conf, "include %q;\n", copyKeys)
	}
	keys := ""
	for _, o := range in.From {
		p := Peer{Name: in.Key.Name, Secret: in.Key.Secret, Addrs: o.Addrs}
		k, err := peerKeys([]Peer{p})
		if err != nil {
			return err
		}
		if keys = k; k == "" {
			return core.Bad("key", core.T("The key is not right.", "Anahtar doğru değil."))
		}
		from := ""
		for _, a := range o.Addrs {
			from += fmt.Sprintf("%s key %q; ", a, p.Name)
		}
		for _, z := range o.Zones {
			name, err := core.Domain("name", z)
			if err != nil {
				return err
			}
			path := copyDir + "/" + name + ".db"
			keep = append(keep, path)
			fmt.Fprintf(&conf, "zone %q { type secondary; primaries { %s}; file %q; allow-notify { key %q; }; allow-transfer { none; }; notify no; };\n", name, from, path, p.Name)
		}
	}
	local := fmt.Sprintf("include %q;\n", zoneConf)
	if len(in.From) > 0 {
		if err := os.MkdirAll(copyDir, 0o750); err != nil {
			return err
		}
		if err := tidyZones(copyDir, keep); err != nil { // BIND has to be able to write before it hears of the zones
			return err
		}
		if err := putKeys(st, copyKeys, keys); err != nil {
			st.back()
			return err
		}
		if err := st.putFor(copyConf, conf.String(), 0o640, groupOf("bind")); err != nil {
			st.back()
			return err
		}
		local += fmt.Sprintf("include %q;\n", copyConf)
	}
	if err := st.put(localConf, local, 0o644); err != nil {
		st.back()
		return err
	}
	if err := run(ctx, "named-checkconf"); err != nil {
		st.back()
		return err
	}
	if len(in.From) == 0 {
		if err := errors.Join(drop(copyConf, copyKeys), os.RemoveAll(copyDir)); err != nil {
			return err
		}
	}
	return reloadDNS(ctx, len(st.changed) > 0)
}

// behind remembers for a few minutes which addresses are behind the names of ALIAS records.
var behind = &finder{ask: net.DefaultResolver.LookupNetIP}

type finder struct {
	mu   sync.Mutex
	ask  func(ctx context.Context, network, host string) ([]netip.Addr, error)
	last map[string]answer
}

type answer struct {
	addrs []netip.Addr
	at    time.Time
}

// look finds the addresses of all ALIAS records. What is in the DNS here is read directly, the rest is asked for; only
// addresses of the internet are taken from there, so that nobody learns names of the network the server is in.
func (f *finder) look(ctx context.Context, zones []core.Zone) func(name string) ([]netip.Addr, bool) {
	here := map[string][]core.Record{}
	var want []string
	for _, z := range zones {
		for _, r := range z.Records {
			name := strings.TrimPrefix(strings.ToLower(r.Name)+"."+z.Name, "@.")
			to := strings.TrimSuffix(strings.ToLower(r.Value), ".")
			switch r.Type {
			case "ALIAS":
				if !slices.Contains(want, to) {
					want = append(want, to)
				}
				fallthrough
			case "A", "AAAA", "CNAME":
				here[name] = append(here[name], core.Record{Type: r.Type, Value: strings.Replace(to, "@", z.Name, 1)})
			}
		}
	}
	if len(want) == 0 {
		return func(string) ([]netip.Addr, bool) { return nil, false }
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	fresh, now := map[string]answer{}, time.Now()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	room := make(chan struct{}, 16)
	for _, name := range want {
		addrs, out := follow(here, name)
		if out == "" {
			mu.Lock()
			fresh[name] = answer{addrs, now}
			mu.Unlock()
			continue
		}
		if old, ok := f.last[name]; ok && now.Sub(old.at) < 4*time.Minute {
			mu.Lock()
			fresh[name] = old
			mu.Unlock()
			continue
		}
		wg.Add(1)
		room <- struct{}{}
		go func() {
			defer func() { <-room; wg.Done() }()
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			found, err := f.ask(ctx, "ip", out+".")
			var no *net.DNSError
			if err != nil && (!errors.As(err, &no) || !no.IsNotFound) {
				return
			}
			var good []netip.Addr
			for _, a := range found {
				if a = a.Unmap(); core.Public(a) && !slices.Contains(good, a) && len(good) < 16 {
					good = append(good, a)
				}
			}
			slices.SortFunc(good, func(a, b netip.Addr) int { return cmp.Or(a.BitLen()-b.BitLen(), a.Compare(b)) })
			mu.Lock()
			fresh[name] = answer{good, now}
			mu.Unlock()
		}()
	}
	wg.Wait()
	f.last = fresh
	return func(name string) ([]netip.Addr, bool) {
		a, ok := fresh[name]
		return a.addrs, ok
	}
}

// follow goes from name to name within the zones here. out is the name that somebody else has to be asked for.
func follow(here map[string][]core.Record, name string) (addrs []netip.Addr, out string) {
	for range 8 {
		all := here[name]
		if len(all) == 0 {
			return nil, name
		}
		next := ""
		for _, r := range all {
			if a, err := netip.ParseAddr(r.Value); err == nil && (r.Type == "A" || r.Type == "AAAA") {
				addrs = append(addrs, a)
			} else if r.Type == "CNAME" || r.Type == "ALIAS" {
				next = r.Value
			}
		}
		if next == "" || len(addrs) > 0 {
			return addrs, ""
		}
		name = next
	}
	return nil, "" // a circle
}

// lastBehind reads from a zone file which addresses were written for its ALIAS records.
func lastBehind(text string) map[string][]netip.Addr {
	out := map[string][]netip.Addr{}
	name, to := "", ""
	for l := range strings.Lines(text) {
		f := strings.Fields(l)
		switch {
		case strings.HasPrefix(l, ";=ALIAS ") && len(f) > 4:
			name, to = f[1], strings.TrimSuffix(f[len(f)-1], ".")
		case to != "" && len(f) == 5 && f[0] == name && (f[3] == "A" || f[3] == "AAAA"):
			if a, err := netip.ParseAddr(f[4]); err == nil && !slices.Contains(out[to], a) {
				out[to] = append(out[to], a)
			}
		default:
			to = ""
		}
	}
	return out
}

func (e *Engine) afterDNS(ctx context.Context, log func(string)) error {
	if _, err := write("/etc/bind/named.conf.options", `// Written by the panel. This server answers only for its own domains and looks up nothing for strangers.
options {
	directory "/var/cache/bind";
	recursion no;
	allow-query { any; };
	allow-transfer { none; };
	listen-on-v6 { any; };
	version "none";
	minimal-responses yes;
	rate-limit { responses-per-second 20; };
};
`, 0o644); err != nil {
		return err
	}
	if _, err := write(localConf, fmt.Sprintf("include %q;\n", zoneConf), 0o644); err != nil {
		return err
	}
	if err := applyDNS(ctx, Zones{}, nil); err != nil {
		return err
	}
	return systemctl(ctx, "enable", "--now", "named.service")
}
