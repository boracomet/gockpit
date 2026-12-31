package core

import (
	"strings"
	"time"
)

// MailState is everything the mail server of one machine has to know. The panel owns it, the engine makes it true.
type MailState struct {
	Hostname string       `json:"hostname"`
	Server   int64        `json:"server,omitempty"` // the number of this server in the panel
	Panel    string       `json:"panel,omitempty"`  // https://…:8443, where the owner of a mailbox finds the small page of the panel
	Domains  []MailDomain `json:"domains"`
	Boxes    []Mailbox    `json:"boxes"`
	Aliases  []MailAlias  `json:"aliases"`
}

type MailDomain struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Mailbox struct {
	Address string    `json:"address"`
	Hash    string    `json:"hash"` // $6$…, made by sys.hash
	Quota   int       `json:"quota"`
	Off     bool      `json:"off,omitempty"`
	Reply   string    `json:"reply,omitempty"` // an automatic answer
	Subject string    `json:"subject,omitempty"`
	Rules   MailRules `json:"rules,omitzero"`
}

// MailRules is what the owner of a mailbox decides about the mail that comes in.
type MailRules struct {
	From  string `json:"from,omitempty"` // the first and the last day of the automatic answer, 2026-12-31
	Until string `json:"until,omitempty"`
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
	return nil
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
}
