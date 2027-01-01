package core

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// MailState is everything the mail server of one machine has to know. The panel owns it, the engine makes it true.
type MailState struct {
	Hostname string       `json:"hostname"`
	Filter   MailSwitches `json:"filter,omitzero"`
	Limits   MailLimits   `json:"limits,omitzero"`
	Out      MailOut      `json:"out,omitzero"`     // the way for everything that goes out
	Server   int64        `json:"server,omitempty"` // the number of this server in the panel
	Panel    string       `json:"panel,omitempty"`  // https://…:8443, where the owner of a mailbox finds the small page of the panel
	Domains  []MailDomain `json:"domains"`
	Boxes    []Mailbox    `json:"boxes"`
	Aliases  []MailAlias  `json:"aliases"`
}

type MailDomain struct {
	ID      int64      `json:"id"`
	Name    string     `json:"name"`
	Account string     `json:"account,omitempty"` // the user of the system it belongs to
	Spam    SpamRules  `json:"spam,omitzero"`     // for mailboxes that say nothing themselves
	Ways    MailWays   `json:"ways,omitzero"`
	Lists   []MailList `json:"lists,omitempty"`
	Lang    string     `json:"lang,omitempty"` // of its owner, for what the server writes by itself
	// While an account moves, and afterwards while its copy is still on the old server
	Door   string   `json:"door,omitempty"`   // the pages of its mail there: DoorShut, or https://… of the new server they lead to
	Behind []string `json:"behind,omitempty"` // the addresses of the old server, which passes visitors on
}

// DoorShut lets nobody write calendars and contacts that the last round of a move would miss.
const DoorShut = "shut"

// MailSwitches are for the whole server.
type MailSwitches struct {
	NoGrey  bool `json:"no_grey,omitempty"`  // do not make doubtful strangers send a second time
	NoLists bool `json:"no_lists,omitempty"` // do not ask the block lists of the internet
}

type Mailbox struct {
	Address string    `json:"address"`
	Hash    string    `json:"hash"` // $6$…, made by sys.hash
	Quota   int       `json:"quota"`
	Off     bool      `json:"off,omitempty"`
	Reply   string    `json:"reply,omitempty"` // an automatic answer
	Subject string    `json:"subject,omitempty"`
	Rules   MailRules `json:"rules,omitzero"`
	Kept    string    `json:"kept,omitempty"` // in a backup: the automatic answer while it is off
}

// MailRules is what the owner of a mailbox decides about the mail that comes in.
type MailRules struct {
	From    string       `json:"from,omitempty"` // the first and the last day of the automatic answer, 2026-12-31
	Until   string       `json:"until,omitempty"`
	Spam    SpamRules    `json:"spam,omitzero"`
	Filters []MailFilter `json:"filters,omitempty"`
}

// MailLimits say how many receivers a sender may write to within an hour. 0 is the usual number, -1 no limit.
type MailLimits struct {
	Box    int            `json:"box,omitempty"`
	Domain int            `json:"domain,omitempty"`
	Site   int            `json:"site,omitempty"`
	List   int            `json:"list,omitempty"` // all mailing lists of a domain together
	Own    map[string]int `json:"own,omitempty"`  // for single senders: box:ada@example.com, domain:example.com, site:12, account:ada, list:example.com
}

// The usual numbers. Nobody writes to so many people by hand, and a mailing list has its own way.
const (
	BoxLimit    = 200
	DomainLimit = 400
	SiteLimit   = 200
	ListLimit   = 1000
)

// Of returns the limit of a sender.
func (l MailLimits) Of(key string) int {
	if n := l.Own[key]; n != 0 {
		return n
	}
	switch kind, _, _ := strings.Cut(key, ":"); kind {
	case "box":
		return cmp.Or(l.Box, BoxLimit)
	case "domain":
		return cmp.Or(l.Domain, DomainLimit)
	case "list":
		return cmp.Or(l.List, ListLimit)
	}
	return cmp.Or(l.Site, SiteLimit)
}

var reSender = regexp.MustCompile(`^(box|domain|site|account|list):[a-z0-9._+=@-]{1,250}$`)

func (l *MailLimits) Check() error {
	small := func(field string, n int) error {
		if n < -1 || n > 1000000 {
			return Bad(field, T("Write a number, or nothing for the usual one.", "Bir sayı yazın; olağan sayı için boş bırakın."))
		}
		return nil
	}
	for k, n := range l.Own {
		if !reSender.MatchString(k) || len(l.Own) > 5000 {
			return ErrNotFound
		}
		if err := small("limit", n); err != nil {
			return err
		}
	}
	return errors.Join(small("box", l.Box), small("domain", l.Domain), small("site", l.Site))
}

// SpamRules say what goes into the spam folder. The lists hold addresses and @domains.
type SpamRules struct {
	Strength string   `json:"strength,omitempty"` // one of SpamStrengths, "" like the domain
	Allow    []string `json:"allow,omitempty"`
	Block    []string `json:"block,omitempty"`
}

// SpamPoints tells from how many points on a letter goes into the spam folder. The filter refuses it from 15 on.
var SpamPoints = map[string]int{"gentle": 10, "normal": 6, "strict": 3, "off": 0}

func (s *SpamRules) Check() error {
	if _, ok := SpamPoints[s.Strength]; !ok && s.Strength != "" {
		return Bad("strength", T("Choose one from the list.", "Listeden birini seçin."))
	}
	for _, l := range []struct {
		field string
		v     *[]string
	}{{"allow", &s.Allow}, {"block", &s.Block}} {
		var out []string
		for _, a := range *l.v {
			if a = strings.ToLower(strings.TrimSpace(a)); a == "" {
				continue
			}
			var err error
			if local, domain, ok := strings.Cut(a, "@"); ok && local != "" {
				a, err = Email(l.field, a)
			} else {
				if !ok {
					domain = local
				}
				domain, err = Domain(l.field, strings.TrimPrefix(domain, "*."))
				a = "@" + domain
			}
			if err != nil {
				return Bad(l.field, Tf("%q is neither an address nor a domain.", "%q ne bir adres ne de bir alan adı.", a))
			}
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
		if len(out) > 500 {
			return Bad(l.field, T("500 lines are the most.", "En çok 500 satır olabilir."))
		}
		*l.v = out
	}
	return nil
}

// MailFilter does something with the letters that hold a text in one place.
type MailFilter struct {
	In  string `json:"in"` // from, to or subject
	Has string `json:"has"`
	Do  string `json:"do"`           // move, forward or trash
	To  string `json:"to,omitempty"` // the folder or the address
}

func (f *MailFilter) Check() (err error) {
	if !slices.Contains([]string{"from", "to", "subject"}, f.In) {
		return Bad("in", T("Choose one from the list.", "Listeden birini seçin."))
	}
	if f.Has, err = Line("has", f.Has, 200); err != nil {
		return err
	}
	if f.Has == "" {
		return Bad("has", T("Write what to look for.", "Ne aranacağını yazın."))
	}
	switch f.Do {
	case "trash":
		f.To = ""
	case "forward":
		f.To, err = Email("to", f.To)
	case "move":
		if f.To, err = Line("to", f.To, 100); err == nil && (f.To == "" || strings.ContainsAny(f.To, `.\*%~`) || strings.HasPrefix(f.To, "/") || strings.HasSuffix(f.To, "/") || strings.Contains(f.To, "//")) {
			err = Bad("to", T("Write the name of a folder, without dots.", "Bir klasör adı yazın, noktasız."))
		}
	default:
		err = Bad("do", T("Choose one from the list.", "Listeden birini seçin."))
	}
	return err
}

// Check looks at everything a person may have typed.
func (r *MailRules) Check() error {
	for _, d := range []struct {
		field string
		v     *string
	}{{"from", &r.From}, {"until", &r.Until}} {
		*d.v = strings.TrimSpace(*d.v)
		if _, err := time.Parse(time.DateOnly, *d.v); *d.v != "" && err != nil {
			return Bad(d.field, T("Write the day like 2026-12-31.", "Günü 2026-12-31 gibi yazın."))
		}
	}
	if r.From != "" && r.Until != "" && r.Until < r.From {
		return Bad("until", T("The last day is before the first one.", "Son gün ilk günden önce."))
	}
	if len(r.Filters) > 100 {
		return Bad("has", T("100 filters are the most.", "En çok 100 süzgeç olabilir."))
	}
	for i := range r.Filters {
		if err := r.Filters[i].Check(); err != nil {
			return err
		}
	}
	return r.Spam.Check()
}

type MailAlias struct {
	From string   `json:"from"` // info@example.com, or @example.com for everything
	To   []string `json:"to"`
}

// MailWords are the names below a mail domain that its server answers to: mail in the browser, and the places where mail
// programs look for their settings.
var MailWords = []string{"webmail", "mail", "autoconfig", "autodiscover"}

// MailNames are these names in full.
func MailNames(domain string) (out []string) {
	for _, w := range MailWords {
		out = append(out, w+"."+domain)
	}
	return out
}

// MailTicket lets somebody into mail in the browser once. Hosts are names of the server itself where that works too.
type MailTicket struct {
	Code  string   `json:"code"`
	Hosts []string `json:"hosts"`
}

// MailPlace tells mail programs and people where the mail of a domain is.
type MailPlace struct {
	Host  string   `json:"host"`            // the server for IMAP and SMTP whose certificate is right
	Web   string   `json:"web"`             // https://webmail.…, "" while no trusted certificate is there
	Open  []string `json:"open,omitempty"`  // the names this server answers to; a website may have taken one of them
	Names []string `json:"names,omitempty"` // what the certificate of the domain covers
	Until int64    `json:"until,omitempty"`
	Dav   string   `json:"dav,omitempty"`  // calendars and contacts
	Away  bool     `json:"away,omitempty"` // they are on another server, or on their way there
	Lang  string   `json:"lang,omitempty"`
}
