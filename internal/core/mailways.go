package core

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// MailWays say which way the letters of a domain take.
type MailWays struct {
	Where string  `json:"where,omitempty"` // MailHere, MailElse or MailSpare
	Main  string  `json:"main,omitempty"`  // for the spare server: where the mailboxes are, "" to ask the DNS
	Copy  string  `json:"copy,omitempty"`  // an address that gets everything too
	Out   MailOut `json:"out,omitzero"`
}

const (
	MailHere  = ""
	MailElse  = "elsewhere" // the mailboxes that count are at another provider
	MailSpare = "spare"     // this server keeps the mail while the main one is away
)

// MailOut is another server that takes letters and brings them to their receivers.
type MailOut struct {
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	Straight bool   `json:"straight,omitempty"` // for a domain: not the way of the server, but straight to the receiver
}

func (o MailOut) Set() bool { return o.Host != "" }

// MailHost checks the name or the address of a mail server.
func MailHost(field, s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if a, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil && a.Zone() == "" {
		return a.String(), nil
	}
	return Domain(field, s)
}

func (o *MailOut) Check() (err error) {
	if o.Host = strings.TrimSpace(o.Host); o.Host == "" {
		*o = MailOut{Straight: o.Straight}
		return nil
	}
	o.Straight = false
	if o.Host, err = MailHost("host", o.Host); err != nil {
		return err
	}
	if o.Port == 0 {
		o.Port = 587
	}
	if o.Port < 1 || o.Port > 65535 {
		return Bad("port", T("Choose one from the list.", "Listeden birini seçin."))
	}
	o.User = strings.TrimSpace(o.User)
	if strings.ContainsAny(o.User, " :\t\r\n\x00") || len(o.User) > 300 {
		return Bad("user", T("This user name cannot be used.", "Bu kullanıcı adı kullanılamaz."))
	}
	if strings.ContainsAny(o.Password, "\r\n\x00") || strings.TrimSpace(o.Password) != o.Password || len(o.Password) > 1000 {
		return Bad("password", T("This password cannot be used.", "Bu parola kullanılamaz."))
	}
	if (o.User == "") != (o.Password == "") {
		return Bad("password", T("User name and password belong together.", "Kullanıcı adı ve parola birlikte yazılmalı."))
	}
	if _, err := netip.ParseAddr(o.Host); err == nil && o.User != "" {
		return Bad("host", T("Write the name of the server, not its number. A password only goes to a server that can prove its name.", "Sunucunun numarasını değil adını yazın. Parola yalnızca adını kanıtlayabilen bir sunucuya gönderilir."))
	}
	return nil
}

func (w *MailWays) Check(domain string) (err error) {
	if !slices.Contains([]string{MailHere, MailElse, MailSpare}, w.Where) {
		return Bad("where", T("Choose one from the list.", "Listeden birini seçin."))
	}
	if w.Main = strings.TrimSpace(w.Main); w.Where != MailSpare {
		w.Main = ""
	} else if w.Main != "" {
		if w.Main, err = MailHost("main", w.Main); err != nil {
			return err
		}
	}
	if w.Copy = strings.TrimSpace(w.Copy); w.Copy != "" {
		if w.Copy, err = Email("copy", w.Copy); err != nil {
			return err
		}
	}
	return w.Out.Check()
}

// NewBox is a line of a list of mailboxes.
type NewBox struct {
	Name     string
	Password string // "" for one that is made up
	Quota    int    // MB, 0 for the usual size
	Line     int
}

const MostBoxes = 500 // in one list

// ParseBoxes reads a list of mailboxes as a table program saves it: address, password, size in MB. A first line with
// titles puts the columns in another order.
func ParseBoxes(text, domain string) ([]NewBox, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.TrimLeadingSpace, r.LazyQuotes = -1, true, true
	for _, c := range ";\t" { // table programs in Turkish use the semicolon
		if strings.ContainsRune(first, c) {
			r.Comma = c
			break
		}
	}
	titles := map[string]int{}
	for i, words := range [][]string{{"address", "e-mail", "email", "mail", "mailbox", "user", "username", "adres", "e-posta", "eposta", "posta kutusu", "kullanıcı", "kullanıcı adı"}, {"password", "pass", "parola", "şifre", "sifre"}, {"quota", "size", "mb", "quota mb", "kota", "boyut", "kota mb"}} {
		for _, w := range words {
			titles[w] = i
		}
	}
	place := map[int]int{0: 0, 1: 1, 2: 2} // what → column
	var out []NewBox
	seen := map[string]bool{}
	for n := 0; ; n++ {
		f, err := r.Read()
		if err == io.EOF {
			break
		}
		line, _ := r.FieldPos(0)
		wrong := func(why Text) error {
			return Bad("list", Text{EN: fmt.Sprintf("Line %d: %s", line, why.EN), TR: fmt.Sprintf("%d. satır: %s", line, why.TR)})
		}
		if err != nil {
			return nil, Bad("list", T("This is not a list with columns.", "Bu, sütunları olan bir liste değil."))
		}
		if n == 0 {
			found := map[int]int{}
			for i, s := range f {
				if what, ok := titles[strings.ToLower(strings.TrimSpace(s))]; ok {
					found[what] = i
				}
			}
			if _, ok := found[0]; ok {
				place = found
				continue
			}
		}
		get := func(what int) string {
			if i, ok := place[what]; ok && i < len(f) {
				return strings.TrimSpace(f[i])
			}
			return ""
		}
		b := NewBox{Name: strings.ToLower(get(0)), Password: get(1), Line: line}
		if b.Name == "" && b.Password == "" {
			continue
		}
		if name, d, ok := strings.Cut(b.Name, "@"); ok {
			if ascii, err := Domain("list", d); err != nil || ascii != domain {
				return nil, wrong(Tf("%s is not an address of %s.", "%s, %s adresi değil.", b.Name, domain))
			}
			b.Name = name
		}
		if err := MailLocal(b.Name); err != nil {
			return nil, wrong(AsError(err).Msg)
		}
		if q := get(2); q != "" {
			if b.Quota, err = strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ToUpper(q), "MB"))); err != nil || b.Quota < 0 || b.Quota > 10<<20 {
				return nil, wrong(T("The size is a number of MB.", "Boyut, MB olarak bir sayıdır."))
			}
		}
		if seen[b.Name] {
			return nil, wrong(Tf("%s is there twice.", "%s iki kez yazılmış.", b.Name))
		}
		seen[b.Name] = true
		if out = append(out, b); len(out) > MostBoxes {
			return nil, Bad("list", Tf("%d mailboxes at once are the most.", "Bir seferde en çok %d posta kutusu olur.", MostBoxes))
		}
	}
	if len(out) == 0 {
		return nil, Bad("list", T("Write one mailbox on each line.", "Her satıra bir posta kutusu yazın."))
	}
	return out, nil
}

// MailFetch brings the letters of a mailbox over from another provider.
type MailFetch struct {
	Address  string `json:"address"` // the mailbox here
	Host     string `json:"host"`
	Port     int    `json:"port"` // 993, or 143 with STARTTLS
	User     string `json:"user"`
	Password string `json:"password"`
	All      bool   `json:"all"`      // the spam folder and the trash too
	AnyCert  bool   `json:"any_cert"` // take a certificate that does not fit
	Inside   bool   `json:"inside"`   // may be a server in the own network
}

func (m *MailFetch) Check() (err error) {
	if m.Host, err = MailHost("host", m.Host); err != nil {
		return err
	}
	if m.Port == 0 {
		m.Port = 993
	}
	if m.Port != 993 && m.Port != 143 {
		return Bad("port", T("Choose one from the list.", "Listeden birini seçin."))
	}
	if m.User = strings.TrimSpace(m.User); m.User == "" {
		m.User = m.Address
	}
	if m.Password == "" {
		return Bad("password", T("Write the password of the old mailbox.", "Eski posta kutusunun parolasını yazın."))
	}
	if strings.ContainsAny(m.User+m.Password, "\r\n\x00") || len(m.User) > 300 || len(m.Password) > 1000 {
		return Bad("password", T("This password cannot be used.", "Bu parola kullanılamaz."))
	}
	return nil
}
