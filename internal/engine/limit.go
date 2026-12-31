package engine

import (
	"bufio"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Postfix asks here before it takes a letter that somebody of this server sends. The answer depends on how many receivers
// the mailbox, its domain or the website had within the last hour. A stolen password or a broken form then costs the
// server two hundred letters and not its good name.

const (
	postSpool = "/var/spool/postfix/private/"
	burst     = 10 // whoever uses up an hour within so many minutes is held,
	much      = 50 // if it is at least so much. So is who goes on trying after the end.
)

// limitSocket is the way to it as Postfix sees it, from inside its folder.
var limitSocket = "private/" + brand.Bin + "-limit"

// Sending is what one sender did.
type Sending struct {
	Key     string `json:"key"`  // box:ada@example.com, domain:example.com, site:12 or account:ada
	Kind    string `json:"kind"` // the part before the colon
	Name    string `json:"name"` // the part after it, for a site its domain
	Hour    int    `json:"hour"`
	Day     int    `json:"day"`
	Limit   int    `json:"limit"` // -1: none
	Own     bool   `json:"own,omitempty"`
	Refused int    `json:"refused,omitempty"` // within the last hour
	Held    int64  `json:"held,omitempty"`    // since when
}

type sentCount struct {
	minute  int64 // the last one that is counted
	minutes [60]int32
	refused [60]int32
	hours   [24]int32
}

// to moves the hour and the day on.
func (c *sentCount) to(minute int64) {
	if minute <= c.minute {
		return
	}
	for m := max(c.minute+1, minute-59); m <= minute; m++ {
		c.minutes[m%60], c.refused[m%60] = 0, 0
	}
	for h := max(c.minute/60+1, minute/60-23); h <= minute/60; h++ {
		c.hours[h%24] = 0
	}
	c.minute = minute
}

func (c *sentCount) add(n int) {
	c.minutes[c.minute%60] += int32(n)
	c.hours[c.minute/60%24] += int32(n)
}

// last counts the last minutes, at most 60.
func (c *sentCount) last(minutes int64) (n int) {
	for m := c.minute - minutes + 1; m <= c.minute; m++ {
		if m >= 0 {
			n += int(c.minutes[m%60])
		}
	}
	return n
}

func sum(all []int32) (n int) {
	for _, x := range all {
		n += int(x)
	}
	return n
}

// counting is what the engine remembers about senders. It begins anew with the engine, apart from who is held.
type counting struct {
	mu     sync.Mutex
	by     map[string]*sentCount
	held   map[string]int64
	limits core.MailLimits
	owner  map[string]string // which account a mail domain belongs to
	copies map[string]string // where a copy of what a mail domain sends goes
	now    func() time.Time
}

func (c *counting) learn(m core.MailState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limits, c.owner, c.copies = m.Limits, map[string]string{}, map[string]string{}
	for _, d := range m.Domains {
		c.owner[d.Name] = d.Account
		if d.Ways.Copy != "" {
			c.copies[d.Name] = d.Ways.Copy
		}
	}
}

func (c *counting) of(key string) *sentCount {
	x := c.by[key]
	if x == nil {
		x = &sentCount{}
		c.by[key] = x
	}
	x.to(c.now().Unix() / 60)
	return x
}

// foreign says whether an address belongs to a mail domain of somebody else, or lies below one.
func (c *counting) foreign(address, account string) bool {
	_, d, _ := strings.Cut(strings.ToLower(address), "@")
	for d != "" {
		if o, ok := c.owner[d]; ok {
			return o != account
		}
		_, d, _ = strings.Cut(d, ".")
	}
	return false
}

// judge counts a letter to n receivers for these senders and returns why it may not go, or "".
func (c *counting) judge(n int, keys ...string) (why string, hold string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n = max(n, 1)
	minute := func(x *sentCount) *int32 { return &x.refused[x.minute%60] }
	for _, k := range keys {
		if _, ok := c.held[k]; ok {
			*minute(c.of(k)) += int32(n)
			return "Sending is held because very much was sent from here at once. The administrator of this server can release it. / Buradan bir anda cok fazla posta gonderildigi icin gonderim durduruldu. Sunucunun yoneticisi acabilir.", ""
		}
	}
	for _, k := range keys {
		limit := c.limits.Of(k)
		x := c.of(k)
		if limit < 0 || x.last(60)+n <= limit {
			continue
		}
		*minute(x) += int32(n)
		if kind, _, _ := strings.Cut(k, ":"); kind != "domain" && kind != "list" && (x.last(burst) >= much && x.last(burst)+n > limit || sum(x.refused[:]) >= max(limit/2, much)) && x.last(60) > 0 {
			c.held[k] = c.now().Unix()
			hold = k
		}
		what := map[string][2]string{"box": {"This mailbox", "Bu posta kutusu"}, "domain": {"This domain", "Bu alan adi"}, "list": {"The mailing lists of this domain", "Bu alan adinin posta listeleri"}}[strings.Split(k, ":")[0]]
		if what[0] == "" {
			what = [2]string{"This website", "Bu web sitesi"}
		}
		return fmt.Sprintf("%s may write to %d receivers an hour. Try again later. / %s saatte %d aliciya yazabilir. Daha sonra yeniden deneyin.", what[0], limit, what[1], limit), hold
	}
	for _, k := range keys {
		c.of(k).add(n)
	}
	return "", ""
}

// list returns everybody who sent something within a day, the busiest first.
func (c *counting) list() []Sending {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.held {
		c.of(k)
	}
	for k := range c.limits.Own {
		c.of(k)
	}
	out := []Sending{}
	for k := range c.by {
		x := c.of(k)
		s := Sending{Key: k, Hour: x.last(60), Day: sum(x.hours[:]), Limit: c.limits.Of(k), Refused: sum(x.refused[:]), Held: c.held[k]}
		_, s.Own = c.limits.Own[k]
		if s.Kind, s.Name, _ = strings.Cut(k, ":"); s.Day == 0 && s.Refused == 0 && s.Held == 0 && !s.Own {
			delete(c.by, k)
			continue
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Sending) int {
		return cmp.Or(cmp.Compare(b.Held, a.Held), cmp.Compare(b.Hour, a.Hour), cmp.Compare(b.Day, a.Day), cmp.Compare(a.Key, b.Key))
	})
	return out
}

func newCounting() *counting {
	return &counting{by: map[string]*sentCount{}, held: map[string]int64{}, owner: map[string]string{}, now: time.Now}
}

func (e *Engine) limitOps() {
	add(e, "mail.sending", func(context.Context, struct{}, func(string)) (any, error) {
		out := e.count.list()
		for i, s := range out {
			if s.Kind == "site" {
				if x, err := load[core.Site]("sites", s.Name); err == nil {
					out[i].Name = x.Domain
				}
			}
		}
		return out, nil
	})
	add(e, "mail.release", func(_ context.Context, in struct{ Key string }, _ func(string)) (any, error) {
		return nil, e.release(in.Key)
	})
}

// release lets these senders go on, with a fresh hour.
func (e *Engine) release(keys ...string) error {
	c := e.count
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, k := range keys {
		if _, ok := c.held[k]; ok {
			delete(c.held, k)
			delete(c.by, k)
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return save("mail", "held", c.held)
}

// Count answers Postfix until ctx ends.
func (e *Engine) Count(ctx context.Context) {
	if held, err := load[map[string]int64]("mail", "held"); err == nil && held != nil {
		e.count.mu.Lock()
		e.count.held = held
		e.count.mu.Unlock()
	}
	if m, err := mailState(); err == nil {
		e.count.learn(m)
	}
	for ctx.Err() == nil {
		if hasMail() && exists(postSpool) {
			if err := e.countUntilGone(ctx); err != nil && ctx.Err() == nil {
				slog.Error("letters are not counted", "err", err)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
	}
}

func (e *Engine) countUntilGone(ctx context.Context) error {
	path := "/var/spool/postfix/" + limitSocket
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer l.Close()
	u, err := user.Lookup("postfix")
	if err != nil {
		return err
	}
	uid, _ := strconv.Atoi(u.Uid)
	if err := errors.Join(os.Chown(path, uid, 0), os.Chmod(path, 0o600)); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // Postfix may be installed anew and take the socket away
		defer l.Close()
		for ctx.Err() == nil && exists(path) {
			select {
			case <-ctx.Done():
			case <-time.After(20 * time.Second):
			}
		}
	}()
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go func() {
			defer c.Close()
			if err := answerPolicy(c, func() error { return c.SetDeadline(time.Now().Add(10 * time.Minute)) }, e.policy); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
				slog.Debug("question of Postfix", "err", err)
			}
		}()
	}
}

// answerPolicy reads questions of the form name=value, each with an empty line at its end.
func answerPolicy(c io.ReadWriter, alive func() error, f func(map[string]string) string) error {
	in := map[string]string{}
	lines := bufio.NewScanner(c)
	lines.Buffer(make([]byte, 0, 4096), 64<<10)
	for {
		if err := alive(); err != nil {
			return err
		}
		if !lines.Scan() {
			return lines.Err()
		}
		if l := lines.Text(); l != "" {
			k, v, _ := strings.Cut(l, "=")
			if in[k] = v; len(in) > 100 {
				return errors.New("too long")
			}
			continue
		}
		if _, err := io.WriteString(c, "action="+f(in)+"\n\n"); err != nil {
			return err
		}
		clear(in)
	}
}

// policy decides about one letter that has arrived completely.
func (e *Engine) policy(q map[string]string) string {
	const pass = "DUNNO"
	if q["request"] != "smtpd_access_policy" || q["protocol_state"] != "END-OF-MESSAGE" {
		return pass
	}
	if q["policy_context"] == copyContext {
		return e.copyFor(q)
	}
	n, _ := strconv.Atoi(q["recipient_count"])
	var keys []string
	note := pass
	if a := strings.ToLower(q["sasl_username"]); a != "" {
		_, domain, _ := strings.Cut(a, "@")
		keys = []string{"box:" + a, "domain:" + domain}
	} else {
		client, err := netip.ParseAddr(q["client_address"])
		if err != nil || !ownAddress(client.Unmap()) {
			return pass // from outside
		}
		account, ok := programOf(client.Unmap(), q["client_port"], q["server_port"])
		if !ok {
			return "450 4.7.1 The program that sent this is already gone. / Bunu gonderen program artik calismiyor."
		}
		if account == "" {
			return pass // a program of the system
		}
		if account == listUser {
			_, domain, _ := strings.Cut(strings.ToLower(q["sender"]), "@")
			if why, _ := e.count.judge(n, "list:"+domain); why != "" {
				return "450 4.7.1 " + why // the rest of the letter waits for the next hour
			}
			return pass
		}
		if q["sender"] == "" {
			return "554 5.7.1 Write a sender address. / Bir gonderen adresi yazin."
		}
		e.count.mu.Lock()
		foreign := e.count.foreign(q["sender"], account)
		e.count.mu.Unlock()
		if foreign {
			return "554 5.7.1 The sender address belongs to somebody else on this server. / Gonderen adresi bu sunucuda baskasina ait."
		}
		key := "account:" + account
		if id, _, ok := strings.Cut(strings.TrimPrefix(q["helo_name"], "site-"), "."); ok && strings.HasPrefix(q["helo_name"], "site-") {
			if i, err := strconv.ParseInt(id, 10, 64); err == nil && i > 0 {
				if s, err := load[core.Site]("sites", strconv.FormatInt(i, 10)); err == nil && s.Account == account {
					key = "site:" + strconv.FormatInt(i, 10)
				}
			}
		}
		keys, note = []string{key}, "INFO sent by "+key
	}
	why, hold := e.count.judge(n, keys...)
	if hold != "" {
		slog.Warn("sending is held", "who", hold)
		e.count.mu.Lock()
		err := save("mail", "held", e.count.held)
		e.count.mu.Unlock()
		if err != nil {
			slog.Error("who is held is not saved", "err", err)
		}
	}
	if why != "" {
		return "450 4.7.1 " + why
	}
	return note
}

// copyContext marks the second question about a letter: who else gets it.
const copyContext = "copy"

// copyFor sends a copy of a letter to the archive of its domain. It has to come from a mailbox of this server or from a
// program of the account the domain belongs to: a letter from outside may carry any sender, and is no business of theirs.
func (e *Engine) copyFor(q map[string]string) string {
	const none = "DUNNO"
	_, domain, _ := strings.Cut(strings.ToLower(q["sender"]), "@")
	e.count.mu.Lock()
	to, owner := e.count.copies[domain], e.count.owner[domain]
	e.count.mu.Unlock()
	if to == "" {
		return none
	}
	if q["sasl_username"] == "" { // with one, Postfix has compared it with the sender already
		client, err := netip.ParseAddr(q["client_address"])
		if err != nil || !ownAddress(client.Unmap()) {
			return none
		}
		if account, ok := programOf(client.Unmap(), q["client_port"], q["server_port"]); !ok || account != owner {
			return none
		}
	}
	return "BCC " + to
}

// ownAddress says whether a connection from there began on this server. A program may take the way over the address the
// server has on the internet.
func ownAddress(a netip.Addr) bool {
	if a.IsLoopback() {
		return true
	}
	all, _ := net.InterfaceAddrs()
	return slices.ContainsFunc(all, func(x net.Addr) bool {
		p, err := netip.ParsePrefix(x.String())
		return err == nil && p.Addr().Unmap() == a
	})
}

// programOf finds out which account runs the program at the other end of a connection inside this server. ok is false when
// nobody holds it any more: then nobody can say who it was.
func programOf(a netip.Addr, port, to string) (account string, ok bool) {
	p, err1 := strconv.ParseUint(port, 10, 16)
	t, err2 := strconv.ParseUint(to, 10, 16)
	if err1 != nil || err2 != nil {
		return "", false
	}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if uid, ok := holder(string(raw), a, uint16(p), uint16(t)); ok {
			u, err := user.LookupId(strconv.Itoa(uid))
			if err == nil && u.Username == listUser {
				return listUser, true
			}
			if uid < 1000 {
				return "", true
			}
			if err != nil {
				return "", false
			}
			if !exists(brand.Etc + "/state/accounts/" + u.Username + ".json") {
				return "", true
			}
			return u.Username, true
		}
	}
	return "", false
}

// holder looks into a table of the kernel for the user that holds the socket a:from → …:to.
func holder(table string, a netip.Addr, from, to uint16) (uid int, ok bool) {
	want := []string{}
	word := func(b []byte) string { // the kernel writes each four bytes the other way round
		b = slices.Clone(b)
		for i := 0; i < len(b); i += 4 {
			slices.Reverse(b[i : i+4])
		}
		return strings.ToUpper(hex.EncodeToString(b))
	}
	if a.Is4() {
		b := a.As4()
		want = append(want, word(b[:]))
	}
	b := a.As16() // a program may speak IPv4 over a socket for IPv6
	want = append(want, word(b[:]))
	mine, other := fmt.Sprintf(":%04X", from), fmt.Sprintf(":%04X", to)
	for l := range strings.Lines(table) {
		f := strings.Fields(l)
		if len(f) < 10 || !strings.HasSuffix(f[1], mine) || !strings.HasSuffix(f[2], other) || !slices.Contains(want, strings.TrimSuffix(f[1], mine)) {
			continue
		}
		uid, err := strconv.Atoi(f[7])
		return uid, err == nil && f[9] != "0"
	}
	return 0, false
}
