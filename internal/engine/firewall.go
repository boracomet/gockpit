package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/boracomet/gockpit/internal/brand"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

type wall struct {
	mu    sync.Mutex
	timer *time.Timer
	tries map[string][]time.Time
}

const (
	trial   = 60 * time.Second // how long new rules may stand without a confirmation
	banTime = time.Hour
	table   = "inet panel"
)

// Ban is an address that is locked out for a while.
type Ban struct {
	IP   string `json:"ip"`
	Left int    `json:"left"` // seconds
}

func (e *Engine) firewall() {
	add(e, "firewall.get", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		f, err := savedWall()
		if err != nil {
			return nil, err
		}
		e.wall.mu.Lock()
		defer e.wall.mu.Unlock()
		return map[string]any{"rules": f, "trial": e.wall.timer != nil, "bans": bans(ctx), "ssh": sshPorts(ctx)}, nil
	})
	add(e, "firewall.apply", func(ctx context.Context, in core.Firewall, _ func(string)) (any, error) {
		if err := cleanWall(&in); err != nil {
			return nil, err
		}
		e.wall.mu.Lock()
		defer e.wall.mu.Unlock()
		if e.wall.timer != nil {
			e.wall.timer.Stop()
			e.wall.timer = nil
		}
		if err := putWall(ctx, in); err != nil {
			return nil, err
		}
		old, err := savedWall()
		if err != nil {
			return nil, err
		}
		if !in.On || old.On && covered(old.Open, in.Open) {
			return nil, save("firewall", "rules", in)
		}
		// Somebody may have locked themselves out. Without a word from them the old rules come back.
		if err := save("firewall", "trial", in); err != nil {
			return nil, err
		}
		e.wall.timer = time.AfterFunc(trial, func() {
			e.wall.mu.Lock()
			defer e.wall.mu.Unlock()
			if e.wall.timer == nil {
				return
			}
			e.wall.timer = nil
			if err := putWall(context.Background(), old); err != nil {
				slog.Error("old firewall rules not put back", "err", err)
			}
		})
		return map[string]any{"trial": int(trial.Seconds())}, nil
	})
	add(e, "firewall.confirm", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		e.wall.mu.Lock()
		defer e.wall.mu.Unlock()
		if e.wall.timer == nil {
			return nil, core.Conflict(core.T("The minute is over, so the old rules are back. Try again.", "Bir dakika doldu, eski kurallar geri geldi. Yeniden deneyin."))
		}
		e.wall.timer.Stop()
		e.wall.timer = nil
		in, err := load[core.Firewall]("firewall", "trial")
		if err != nil {
			return nil, err
		}
		return nil, save("firewall", "rules", in)
	})
	add(e, "firewall.ban", func(ctx context.Context, in struct{ IP string }, _ func(string)) (any, error) {
		return nil, ban(ctx, in.IP)
	})
	add(e, "firewall.unban", func(ctx context.Context, in struct{ IP string }, _ func(string)) (any, error) {
		a, err := netip.ParseAddr(in.IP)
		if err != nil {
			return nil, core.ErrNotFound
		}
		return nil, run(ctx, "nft", "delete", "element", "inet", "panel", set("ban", a), "{", a.String(), "}")
	})
}

func covered(old, now []core.Port) bool {
	return !slices.ContainsFunc(old, func(p core.Port) bool { return !slices.Contains(now, p) })
}

// StandardPorts are what a server with this panel needs.
var StandardPorts = []core.Port{
	{Number: 80, Proto: "tcp", Note: "http"}, {Number: 443, Proto: "tcp", Note: "https"}, {Number: 443, Proto: "udp", Note: "http3"},
	{Number: 25, Proto: "tcp", Note: "smtp"}, {Number: 465, Proto: "tcp", Note: "smtps"}, {Number: 587, Proto: "tcp", Note: "submission"},
	{Number: 143, Proto: "tcp", Note: "imap"}, {Number: 993, Proto: "tcp", Note: "imaps"}, {Number: 995, Proto: "tcp", Note: "pop3s"}, {Number: 4190, Proto: "tcp", Note: "sieve"},
	{Number: 53, Proto: "tcp", Note: "dns"}, {Number: 53, Proto: "udp", Note: "dns"},
	{Number: 21, Proto: "tcp", Note: "ftp"}, {Number: 40110, To: 40210, Proto: "tcp", Note: "ftp"},
}

func savedWall() (core.Firewall, error) {
	f, err := load[core.Firewall]("firewall", "rules")
	if errors.Is(err, core.ErrNotFound) {
		return core.Firewall{Open: StandardPorts, Block: []string{}, Trust: []string{}, Guard: true}, nil
	}
	return f, err
}

func cleanWall(f *core.Firewall) (err error) {
	for i, p := range f.Open {
		if p.Proto != "tcp" && p.Proto != "udp" || p.Number < 1 || p.Number > 65535 || p.To != 0 && (p.To <= p.Number || p.To > 65535) {
			return core.Bad("open", core.T("A port is a number from 1 to 65535.", "Port, 1 ile 65535 arasında bir sayıdır."))
		}
		if f.Open[i].Note, err = core.Line("note", p.Note, 100); err != nil {
			return err
		}
	}
	for _, l := range [][]string{f.Block, f.Trust} {
		for i := range l {
			if l[i], err = core.Net("block", l[i]); err != nil {
				return err
			}
			if strings.HasSuffix(l[i], "/0") {
				return core.Bad("block", core.T("This would mean everybody.", "Bu, herkes demek olur."))
			}
		}
	}
	return nil
}

func sshPorts(ctx context.Context) []int {
	out := []int{}
	_ = sshdReady()
	s, _ := output(ctx, "sshd", "-T")
	for l := range strings.Lines(s) {
		if v, ok := strings.CutPrefix(l, "port "); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				out = append(out, n)
			}
		}
	}
	if len(out) == 0 {
		out = []int{22}
	}
	return out
}

// PortFile holds the port of the panel. The firewall never closes it.
var PortFile = filepath.Join(brand.Etc, "port")

func panelPort() int {
	raw, err := os.ReadFile(PortFile)
	if err != nil {
		return 8443
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 8443
	}
	return n
}

// toolPorts is where the tools for databases answer: beside the panel, so only where the panel runs.
func toolPorts() []int {
	if !exists(PortFile) {
		return nil
	}
	return []int{core.ToolPort(panelPort())}
}

func set(name string, a netip.Addr) string {
	if a.Is4() {
		return name + "4"
	}
	return name + "6"
}

// Rules writes the whole table. It only ever touches its own, so rules of others stay.
//
// closed are ports of the server's own services on localhost, such as the spam filter: they ask for no password,
// so the programs of customers may not talk to them.
// more are rules for programs with a user of their own, such as the tunnels.
func Rules(f core.Firewall, always, customers, closed []int, more ...string) string {
	var b strings.Builder
	b.WriteString("table " + table + " {}\ndelete table " + table + "\ntable " + table + " {\n")
	for _, s := range []struct {
		name string
		list []string
	}{{"block", f.Block}, {"trust", f.Trust}} {
		for _, v := range []string{"4", "6"} {
			var in []string
			for _, n := range s.list {
				if strings.Contains(n, ":") == (v == "6") {
					in = append(in, n)
				}
			}
			fmt.Fprintf(&b, "\tset %s%s { type ipv%s_addr; flags interval; auto-merge;", s.name, v, v)
			if len(in) > 0 {
				b.WriteString(" elements = { " + strings.Join(in, ", ") + " }")
			}
			b.WriteString(" }\n")
		}
	}
	b.WriteString("\tset ban4 { type ipv4_addr; flags timeout; size 65536; }\n\tset ban6 { type ipv6_addr; flags timeout; size 65536; }\n")
	b.WriteString("\tchain input {\n\t\ttype filter hook input priority -5; policy accept;\n\t\tiif lo accept\n" +
		"\t\tip saddr @trust4 accept\n\t\tip6 saddr @trust6 accept\n\t\tip saddr @block4 drop\n\t\tip6 saddr @block6 drop\n\t\tip saddr @ban4 drop\n\t\tip6 saddr @ban6 drop\n")
	if f.On {
		b.WriteString("\t\tct state established,related accept\n\t\tct state invalid drop\n\t\tmeta l4proto { icmp, icmpv6 } accept\n\t\tudp dport { 68, 546 } accept\n")
		for _, p := range always {
			fmt.Fprintf(&b, "\t\ttcp dport %d accept\n", p)
		}
		b.WriteString("\t\ttcp dport 8444 accept\n")
		for _, p := range f.Open {
			port := strconv.Itoa(p.Number)
			if p.To > 0 {
				port += "-" + strconv.Itoa(p.To)
			}
			fmt.Fprintf(&b, "\t\t%s dport %s accept\n", p.Proto, port)
		}
		b.WriteString("\t\tdrop\n")
	}
	// The users inside of containers count as customers too: whoever talks podman into starting something outside of the
	// network of the container is still not let through.
	fmt.Fprintf(&b, "\t}\n\tset customers { type uid; flags interval; elements = { %s }", strings.Join(append(strings.Fields(strings.ReplaceAll(numbers(customers), ",", "")), fmt.Sprintf("%d-%d", firstRange, lastRange-1)), ", "))
	b.WriteString(" }\n\tchain output {\n\t\ttype filter hook output priority 0; policy accept;\n" + strings.Join(more, ""))
	if len(closed) > 0 {
		b.WriteString("\t\toif lo meta skuid @customers tcp dport { " + numbers(closed) + " } reject with tcp reset\n")
	}
	// A site that was broken into cannot send spam around the mail server.
	b.WriteString("\t\toif lo accept\n\t\tmeta skuid @customers tcp dport 25 reject\n\t}\n}\n")
	return b.String()
}

func numbers(n []int) string {
	out := make([]string, len(n))
	for i := range n {
		out[i] = strconv.Itoa(n[i])
	}
	return strings.Join(out, ", ")
}

// closedPorts: Redis, Memcached (it may listen on UDP too, but not by default), the spam filter with its web page, and the
// door of webmail, which believes what the web server in front says about its visitors.
var closedPorts = []int{6379, doorPort, 11211, 11332, 11333, 11334}

// watchCustomer brings a new customer under the rules above without writing them anew.
func watchCustomer(ctx context.Context, uid int) error {
	if !has("nft") {
		return nil
	}
	if _, err := output(ctx, "nft", "list", "set", "inet", "panel", "customers"); err != nil {
		return nil // no rules yet: the guard writes them all when it starts
	}
	return run(ctx, "nft", "add", "element", "inet", "panel", "customers", "{", strconv.Itoa(uid), "}")
}

func putWall(ctx context.Context, f core.Firewall) error {
	keep := bans(ctx)
	accounts, err := loadAll[core.Account]("accounts")
	if err != nil {
		return err
	}
	var ids []int
	for _, a := range accounts {
		if uid, _, err := idsOf(a.Name); err == nil {
			ids = append(ids, uid)
		}
	}
	always := append(append(sshPorts(ctx), panelPort()), toolPorts()...)
	more := ""
	if uid, there := relayUID(); there {
		more = relayRules(uid)
	}
	if v, err := savedVPN(); err == nil && v.Port > 0 {
		f.Open = append(slices.Clone(f.Open), core.Port{Number: v.Port, Proto: "udp"})
	}
	text := Rules(f, always, ids, closedPorts, more)
	for _, b := range keep {
		if a, err := netip.ParseAddr(b.IP); err == nil && b.Left > 0 {
			text += fmt.Sprintf("add element %s %s { %s timeout %ds }\n", table, set("ban", a), a, b.Left)
		}
	}
	return cmd{name: "nft", args: []string{"-f", "-"}, in: strings.NewReader(text)}.run(ctx)
}

func bans(ctx context.Context) []Ban {
	out := []Ban{}
	for _, v := range []string{"ban4", "ban6"} {
		s, err := output(ctx, "nft", "-j", "list", "set", "inet", "panel", v)
		if err != nil {
			continue
		}
		var in struct {
			Nftables []struct {
				Set *struct {
					Elem []struct {
						Elem struct {
							Val     string `json:"val"`
							Expires int    `json:"expires"`
						} `json:"elem"`
					} `json:"elem"`
				} `json:"set"`
			} `json:"nftables"`
		}
		if json.Unmarshal([]byte(s), &in) != nil {
			continue
		}
		for _, x := range in.Nftables {
			if x.Set != nil {
				for _, el := range x.Set.Elem {
					out = append(out, Ban{IP: el.Elem.Val, Left: el.Elem.Expires})
				}
			}
		}
	}
	return out
}

func ban(ctx context.Context, ip string) error {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return core.ErrNotFound
	}
	a = a.Unmap()
	if a.IsLoopback() || a.IsUnspecified() {
		return nil
	}
	return run(ctx, "nft", "add", "element", "inet", "panel", set("ban", a), "{", a.String(), "timeout", strconv.Itoa(int(banTime.Seconds()))+"s", "}")
}

var guesses = []*regexp.Regexp{
	regexp.MustCompile(`^Failed password for .* from ([0-9a-fA-F.:]+) port`),
	regexp.MustCompile(`^Invalid user .* from ([0-9a-fA-F.:]+)`),
	regexp.MustCompile(`auth failed.* rip=([0-9a-fA-F.:]+),`),
	regexp.MustCompile(`\[([0-9a-fA-F.:]+)\](?::[0-9]+)?: SASL [A-Z0-9-]+ authentication failed`),
	regexp.MustCompile(`\(\?@([0-9a-fA-F.:]+)\) \[WARNING\] Authentication failed`),
}

// Guesser finds the address of somebody who typed a wrong password in a line of the system log.
func Guesser(line string) string {
	for _, re := range guesses {
		if m := re.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return ""
}

func (e *Engine) raiseWall(ctx context.Context) error {
	e.wall.mu.Lock()
	defer e.wall.mu.Unlock()
	return e.lift(ctx)
}

// lift writes the rules anew that stand at the moment, also when they are on trial.
func (e *Engine) lift(ctx context.Context) error {
	f, err := savedWall()
	if e.wall.timer != nil {
		f, err = load[core.Firewall]("firewall", "trial")
	}
	if err != nil {
		return err
	}
	return putWall(ctx, f)
}

// Guard puts the saved rules in place and locks out whoever guesses passwords.
func (e *Engine) Guard(ctx context.Context) {
	if has("nft") {
		if err := e.raiseWall(ctx); err != nil {
			slog.Error("firewall not started", "err", err)
		}
	}
	for ctx.Err() == nil {
		c := exec.CommandContext(ctx, "journalctl", "-f", "-n", "0", "-o", "cat", "-t", "sshd", "-t", "sshd-session", "-t", "dovecot", "-t", "postfix/submission/smtpd", "-t", "postfix/submissions/smtpd", "-t", "pure-ftpd")
		p, err := c.StdoutPipe()
		if err == nil {
			err = c.Start()
		}
		if err == nil {
			for s := bufio.NewScanner(p); s.Scan(); {
				if ip := Guesser(s.Text()); ip != "" {
					e.guessed(ctx, ip)
				}
			}
			_ = c.Wait()
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func (e *Engine) guessed(ctx context.Context, ip string) {
	f, err := savedWall()
	if err != nil || !f.Guard {
		return
	}
	e.wall.mu.Lock()
	defer e.wall.mu.Unlock()
	if e.wall.tries == nil || len(e.wall.tries) > 20_000 {
		e.wall.tries = map[string][]time.Time{}
	}
	now := time.Now()
	recent := slices.DeleteFunc(e.wall.tries[ip], func(t time.Time) bool { return now.Sub(t) > 10*time.Minute })
	if recent = append(recent, now); len(recent) < 6 {
		e.wall.tries[ip] = recent
		return
	}
	delete(e.wall.tries, ip)
	if err := ban(ctx, ip); err != nil {
		slog.Error("address not locked out", "ip", ip, "err", err)
	}
}
