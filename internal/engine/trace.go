package engine

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// What happened to a letter, put together from the log of the mail programs.

// Trail is the way of one letter.
type Trail struct {
	ID   string `json:"id"` // the number Postfix gave it
	At   int64  `json:"at"`
	From string `json:"from"`
	Via  string `json:"via"`            // the mailbox that signed in, site:12, or the server it came from
	Site string `json:"site,omitempty"` // the domain of that website
	Size int64  `json:"size,omitempty"`
	To   []Fate `json:"to"`
	note string // its Message-ID
	done bool
}

// Fate is what became of it for one receiver.
type Fate struct {
	Address string `json:"address"`
	State   string `json:"state"` // inbox, folder, sent, waiting, returned, refused, later, deleted or "" for unknown
	Folder  string `json:"folder,omitempty"`
	Why     string `json:"why,omitempty"` // what the other side or the filter said
	At      int64  `json:"at"`
}

// Words say it for people.
func (f Fate) Words() core.Text {
	switch f.State {
	case "inbox":
		return core.T("arrived in the inbox", "gelen kutusuna ulaştı")
	case "folder":
		switch f.Folder {
		case "Junk":
			return core.T("arrived, but went into the spam folder", "ulaştı ama Spam klasörüne gitti")
		case "Trash":
			return core.T("a filter put it into the trash", "bir süzgeç çöp kutusuna attı")
		}
		return core.Tf("arrived in the folder %s", "%s klasörüne ulaştı", f.Folder)
	case "sent":
		return core.T("the other mail server took it", "karşıdaki posta sunucusu teslim aldı")
	case "waiting":
		return core.T("waits, it is tried again by itself", "bekliyor, kendiliğinden yeniden denenecek")
	case "later":
		return core.T("not taken yet, the sender shall try again later", "henüz alınmadı, gönderen daha sonra yeniden denesin")
	case "returned":
		return core.T("could not be delivered, the sender was told", "teslim edilemedi, gönderene bildirildi")
	case "refused":
		return core.T("refused", "geri çevrildi")
	case "deleted":
		return core.T("deleted by hand while it waited", "beklerken elle silindi")
	}
	return core.T("on its way", "yolda")
}

// Origin says where it came from.
func (t Trail) Origin() core.Text {
	if a, ok := strings.CutPrefix(t.Via, "account:"); ok {
		return core.Tf("sent by a program of %s", "%s hesabının bir programı gönderdi", a)
	}
	switch {
	case t.Via == "":
		return core.Text{}
	case t.Site != "":
		return core.Tf("sent by the website %s", "%s web sitesi gönderdi", t.Site)
	case strings.HasPrefix(t.Via, "site:"):
		return core.T("sent by a website", "bir web sitesi gönderdi")
	case strings.HasPrefix(t.Via, "localhost["):
		return core.T("sent by this server", "bu sunucu gönderdi")
	case strings.Contains(t.Via, "@"):
		return core.Tf("sent by %s", "%s gönderdi", t.Via)
	}
	return core.Tf("came from %s", "geldiği yer: %s", t.Via)
}

type TraceQuery struct {
	Who   string   `json:"who"`   // an address, a domain or a part of one
	From  int64    `json:"from"`  // seconds
	Until int64    `json:"until"` // 0: now
	Only  []string `json:"only"`  // the domains the asking person may see, empty for all
}

const mostTrails = 100

var (
	reWho     = regexp.MustCompile(`^[a-z0-9._+=@-]{2,200}$`)
	reLogLine = regexp.MustCompile(`^([0-9]+)\.[0-9]+ \S+ ([^\s\[:]+)(?:\[[0-9]+\])?: (.*)$`)
	reLogID   = regexp.MustCompile(`^([0-9A-Za-z]{6,30}): (.*)$`)
	reLogFrom = regexp.MustCompile(`\bfrom=<([^>]*)>`)
	reLogTo   = regexp.MustCompile(`\bto=<([^>]*)>`)
	reLogOrig = regexp.MustCompile(`\borig_to=<([^>]*)>`)
	reLogSasl = regexp.MustCompile(`sasl_username=(\S+)`)
	reLogHost = regexp.MustCompile(`^client=([^\s,]+)`)
	reLogSize = regexp.MustCompile(`\bsize=([0-9]+)`)
	reLogStat = regexp.MustCompile(`status=([a-z]+)(?:, | )?(.*)$`)
	reLogNote = regexp.MustCompile(`message-id=(<\S{1,250}>)`)
	reLogBy   = regexp.MustCompile(`: sent by ((?:site|account):[^\s;]+);`)
	reLogSaid = regexp.MustCompile(`: ([245]\d\d )?([245]\.\d+\.\d+ .*?); from=<`)
	reLogKept = regexp.MustCompile(`^lmtp\(([^)]+)\).*?: msgid=(<\S{1,250}>): (.*)$`)
	reLogDir  = regexp.MustCompile(`stored mail into mailbox '(.*)'$`)
)

func (e *Engine) traceOps() {
	add(e, "mail.trace", func(ctx context.Context, q TraceQuery, _ func(string)) (any, error) { return trace(ctx, q) })
}

func trace(ctx context.Context, q TraceQuery) ([]Trail, error) {
	q.Who = strings.ToLower(strings.TrimSpace(q.Who))
	if q.Who != "" && !reWho.MatchString(q.Who) {
		return nil, core.Bad("who", core.T("Write an address or a part of one.", "Bir adres ya da adresin bir parçasını yazın."))
	}
	for i, d := range q.Only {
		var err error
		if q.Only[i], err = core.Domain("domain", d); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	look := func(unit, pattern string, most int) ([]string, error) {
		args := []string{"-q", "--no-pager", "-o", "short-unix", "-r", "-n", strconv.Itoa(most), "-u", unit, "--since", "@" + strconv.FormatInt(q.From, 10), "--case-sensitive=no", "--grep", pattern}
		if q.Until > 0 {
			args = append(args, "--until", "@"+strconv.FormatInt(q.Until, 10))
		}
		s, err := output(ctx, "journalctl", args...)
		if err != nil && s == "" { // nothing found is an error for it
			return nil, ctx.Err()
		}
		all := strings.Split(s, "\n")
		slices.Reverse(all)
		return all, nil
	}
	const postfix = "postfix*.service"
	// First which letters it is about, newest first, then everything about these.
	find := func(who string) ([]string, error) {
		pattern := `: from=<|NOQUEUE: `
		if who != "" {
			pattern = `(from|to|sasl_username)=<?[^ >]*` + who
		}
		return look(postfix, pattern, 4000)
	}
	lines, err := find(regexp.QuoteMeta(q.Who))
	if err != nil {
		return nil, err
	}
	ids, alone := idsIn(lines)
	if len(q.Only) > 0 {
		var names []string
		for _, d := range q.Only {
			names = append(names, "@"+regexp.QuoteMeta(d))
		}
		if lines, err = find("(" + strings.Join(names, "|") + ")"); err != nil {
			return nil, err
		}
		mine, _ := idsIn(lines)
		ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(mine, id) })
	}
	if len(ids) > mostTrails {
		ids = ids[:mostTrails]
	}
	lines = alone
	if len(ids) > 0 {
		more, err := look(postfix, "^("+strings.Join(ids, "|")+"): ", 20000)
		if err != nil {
			return nil, err
		}
		lines = append(lines, more...)
	}
	all := trails(lines)
	var notes []string
	for _, t := range all {
		if t.note != "" && slices.ContainsFunc(t.To, func(f Fate) bool { return f.State == "inbox" }) {
			notes = append(notes, regexp.QuoteMeta(t.note))
		}
	}
	if len(notes) > 0 {
		kept, err := look("dovecot.service", "msgid=("+strings.Join(notes, "|")+"): ", 5000)
		if err != nil {
			return nil, err
		}
		folders(all, kept)
	}
	here := map[string]bool{}
	if m, err := mailState(); err == nil {
		for _, d := range m.Domains {
			here[d.Name] = true
		}
	}
	out := visible(all, q.Only, here)
	for i, t := range out {
		if id, ok := strings.CutPrefix(t.Via, "site:"); ok {
			if s, err := load[core.Site]("sites", id); err == nil {
				out[i].Site = s.Domain
			}
		}
	}
	return out, nil
}

// idsIn returns the numbers of letters in these lines, the newest first, and the lines about letters that got no number.
func idsIn(lines []string) (ids, alone []string) {
	seen := map[string]bool{}
	for _, l := range slices.Backward(lines) {
		m := reLogLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if strings.HasPrefix(m[3], "NOQUEUE: ") {
			alone = append(alone, l)
		} else if id := reLogID.FindStringSubmatch(m[3]); id != nil && !seen[id[1]] {
			seen[id[1]] = true
			ids = append(ids, id[1])
		}
	}
	return ids, alone
}

// trails puts the lines of the log together, oldest first.
func trails(lines []string) []*Trail {
	var all []*Trail
	open := map[string]*Trail{}
	for _, l := range lines {
		m := reLogLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		at, _ := strconv.ParseInt(m[1], 10, 64)
		id := reLogID.FindStringSubmatch(m[3])
		if id == nil {
			continue
		}
		text := id[2]
		t := open[id[1]]
		if t == nil || t.done && id[1] == "NOQUEUE" || t.done && (strings.HasPrefix(text, "client=") || strings.HasPrefix(text, "uid=")) {
			t = &Trail{ID: id[1], At: at}
			if id[1] == "NOQUEUE" {
				t.ID, t.done = "", true
			}
			open[id[1]] = t
			all = append(all, t)
		}
		one := func(re *regexp.Regexp) string {
			if m := re.FindStringSubmatch(text); m != nil {
				return m[1]
			}
			return ""
		}
		switch {
		case strings.HasPrefix(text, "client="):
			t.Via = cmp.Or(one(reLogSasl), one(reLogHost))
		case strings.HasPrefix(text, "message-id="):
			t.note = one(reLogNote)
		case strings.Contains(text, ": sent by ") && strings.HasPrefix(text, "info: "):
			t.Via = cmp.Or(one(reLogBy), t.Via)
			if to := one(reLogTo); to != "" {
				t.put(Fate{Address: to, At: at})
			}
		case strings.HasPrefix(text, "reject: "), strings.HasPrefix(text, "milter-reject: "):
			t.From = cmp.Or(t.From, one(reLogFrom))
			f := Fate{Address: one(reLogTo), State: "refused", At: at}
			if s := reLogSaid.FindStringSubmatch(text); s != nil {
				if f.Why = strings.Replace(s[2], "<END-OF-MESSAGE>: End-of-data rejected: ", "", 1); strings.HasPrefix(s[2], "4") {
					f.State = "later"
				}
			}
			t.put(f)
			t.done = true
		case strings.HasPrefix(text, "from=<"):
			t.From = one(reLogFrom)
			if n := one(reLogSize); n != "" {
				t.Size, _ = strconv.ParseInt(n, 10, 64)
			}
			if strings.Contains(text, "status=expired") {
				for i := range t.To {
					if t.To[i].State == "waiting" {
						t.To[i].State, t.To[i].At = "returned", at
					}
				}
			}
		case strings.HasPrefix(text, "to=<"):
			f := Fate{Address: cmp.Or(one(reLogOrig), one(reLogTo)), At: at}
			s := reLogStat.FindStringSubmatch(text)
			if s == nil {
				break
			}
			f.Why = strings.TrimSuffix(strings.TrimPrefix(s[2], "("), ")")
			switch s[1] {
			case "sent":
				if f.State = "sent"; strings.Contains(text, "dovecot-lmtp]") {
					f.State, f.Why, f.Address = "inbox", "", one(reLogTo)
				}
			case "deferred":
				f.State = "waiting"
			case "bounced", "expired":
				f.State = "returned"
			}
			t.put(f)
		case text == "removed":
			if t.done = true; strings.HasSuffix(m[2], "postsuper") {
				for i := range t.To {
					if t.To[i].State == "waiting" {
						t.To[i].State, t.To[i].At, t.To[i].Why = "deleted", at, ""
					}
				}
			}
		}
	}
	return all
}

// put notes the newest about a receiver.
func (t *Trail) put(f Fate) {
	for i, x := range t.To {
		if x.Address == f.Address {
			t.To[i] = f
			return
		}
	}
	if len(t.To) < 200 {
		t.To = append(t.To, f)
	}
}

// folders adds in which folder a letter was put.
func folders(all []*Trail, lines []string) {
	for _, l := range lines {
		m := reLogLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		k := reLogKept.FindStringSubmatch(m[3])
		if k == nil {
			continue
		}
		d := reLogDir.FindStringSubmatch(k[3])
		if d == nil || d[1] == "INBOX" {
			continue
		}
		for _, t := range all {
			for i, f := range t.To {
				if t.note == k[2] && f.State == "inbox" && strings.EqualFold(f.Address, k[1]) {
					t.To[i].State, t.To[i].Folder = "folder", d[1]
				}
			}
		}
	}
}

// sentHere says whether a website or a program of this server sent it.
func sentHere(via string) bool {
	return strings.HasPrefix(via, "site:") || strings.HasPrefix(via, "account:") || strings.HasPrefix(via, "localhost[")
}

// visible leaves out what is not the business of the owner of these domains, and turns the newest up. here are the mail
// domains of this server: who gets mail there stays with their owners, and so does the folder it went to.
func visible(all []*Trail, only []string, here map[string]bool) []Trail {
	mine := func(a string) bool {
		_, d, _ := strings.Cut(strings.ToLower(a), "@")
		return len(only) == 0 || slices.Contains(only, d)
	}
	out := []Trail{}
	for _, x := range slices.Backward(all) {
		t := *x
		t.To = slices.Clone(t.To)
		if !mine(t.From) && !mine(t.Via) {
			t.To = slices.DeleteFunc(t.To, func(f Fate) bool { return !mine(f.Address) })
			if len(t.To) == 0 {
				continue
			}
		} else if strangers := !mine(t.Via) && !sentHere(t.Via); strangers { // anybody outside can write our address as the sender
			t.To = slices.DeleteFunc(t.To, func(f Fate) bool {
				_, d, _ := strings.Cut(strings.ToLower(f.Address), "@")
				return !mine(f.Address) && here[d]
			})
			if len(t.To) == 0 {
				continue
			}
		}
		for i, f := range t.To {
			if !mine(f.Address) && (f.State == "folder" || f.State == "inbox") {
				t.To[i].State, t.To[i].Folder = "sent", ""
			}
		}
		if t.To == nil {
			t.To = []Fate{}
		}
		if t.From == "" && t.Via == "" && len(t.To) == 0 {
			continue
		}
		out = append(out, t)
	}
	slices.SortStableFunc(out, func(a, b Trail) int { return cmp.Compare(b.At, a.At) })
	return out[:min(len(out), mostTrails)]
}
