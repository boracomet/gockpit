package panel

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
)

// The names of a mail domain: the records in the DNS, the certificate, and where mail programs find it.

// MailPlace tells where the mail of a domain is.
func (p *Panel) MailPlace(ctx context.Context, d MailDomain) (core.MailPlace, error) {
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return core.MailPlace{}, err
	}
	all := map[string]core.MailPlace{}
	if err := c.Call(ctx, "mail.places", struct{}{}, &all, nil); err != nil {
		return core.MailPlace{}, err
	}
	at := all[d.Name]
	if at.Host == "" {
		at.Host = p.Hostname(ctx, d.Server)
	}
	return at, nil
}

// MailRecords are the DNS records a domain needs so that its mail arrives and is trusted. The second list makes mail
// programs find everything by themselves.
func (p *Panel) MailRecords(ctx context.Context, d MailDomain) (need, more []core.Record, err error) {
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return nil, nil, err
	}
	var i engine.Info
	if err := c.Call(ctx, "sys.info", struct{}{}, &i, nil); err != nil {
		return nil, nil, err
	}
	keys := map[string]string{}
	if err := c.Call(ctx, "mail.dkim", struct{}{}, &keys, nil); err != nil {
		return nil, nil, err
	}
	at, err := p.MailPlace(ctx, d)
	if err != nil {
		return nil, nil, err
	}
	host := p.Hostname(ctx, d.Server)
	first := 10
	if d.Ways.Where == core.MailSpare {
		first = 20
	}
	spf := "v=spf1 mx"
	for _, ip := range i.IPs {
		if strings.Contains(ip, ":") {
			spf += " ip6:" + ip
		} else {
			spf += " ip4:" + ip
		}
	}
	need = []core.Record{{Name: "@", Type: "MX", Value: host, Prio: first}, {Name: "@", Type: "TXT", Value: spf + " ~all"}, {Name: "_dmarc", Type: "TXT", Value: "v=DMARC1; p=quarantine"}}
	if k := keys[d.Name]; k != "" {
		need = append(need, core.Record{Name: "panel._domainkey", Type: "TXT", Value: k})
	}
	switch d.Ways.Where { // the other provider says what the domain needs for its mail
	case core.MailElse:
		return need[2:], nil, nil
	case core.MailSpare:
		return append(need[:1:1], need[2:]...), nil, nil
	}
	for _, n := range at.Open {
		for _, ip := range outside(i.IPs) {
			kind := "A"
			if strings.Contains(ip, ":") {
				kind = "AAAA"
			}
			more = append(more, core.Record{Name: strings.TrimSuffix(n, "."+d.Name), Type: kind, Value: ip})
		}
	}
	if slices.Contains(at.Open, "mail."+d.Name) {
		host = "mail." + d.Name
	}
	for _, s := range []struct {
		name string
		port int
	}{{"_imaps", 993}, {"_submissions", 465}, {"_submission", 587}, {"_pop3s", 995}} {
		more = append(more, core.Record{Name: s.name + "._tcp", Type: "SRV", Value: "1 " + strconv.Itoa(s.port) + " " + host})
	}
	if web, ok := strings.CutPrefix(strings.TrimSuffix(at.Dav, "/dav/"), "https://"); ok {
		for _, s := range []string{"_caldavs", "_carddavs"} {
			more = append(more, core.Record{Name: s + "._tcp", Type: "SRV", Value: "1 443 " + web}, core.Record{Name: s + "._tcp", Type: "TXT", Value: "path=/dav/"})
		}
	}
	return need, more, nil
}

// outside leaves out addresses that lead nowhere on the internet, unless there are no others.
func outside(ips []string) []string {
	out := slices.DeleteFunc(slices.Clone(ips), func(s string) bool {
		ip, err := netip.ParseAddr(s)
		return err != nil || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	})
	if len(out) == 0 {
		return ips
	}
	return out
}

// MailToZone writes these records into the zone of the domain when this panel looks after its DNS.
func (p *Panel) MailToZone(ctx context.Context, u *User, id int64) error {
	d, err := p.MailDomain(ctx, u, id)
	if err != nil {
		return err
	}
	z, err := p.zoneByName(ctx, d.Name)
	if err != nil {
		return core.Conflict(core.T("The DNS of this domain is not on this panel. Copy the records to the place where it is.", "Bu alan adının DNS'i bu panelde değil. Kayıtları DNS'in olduğu yere kopyalayın."))
	}
	need, more, err := p.MailRecords(ctx, d)
	if err != nil {
		return err
	}
	if err := p.changeZone(ctx, u, z.ID, "dns.mail", func(z *Zone) error {
		for _, r := range need {
			z.Records = slices.DeleteFunc(z.Records, func(o core.Record) bool {
				if r.Type == "MX" && d.Ways.Where == core.MailSpare && o.Value != r.Value {
					return false // the way to the main server
				}
				return o.Name == r.Name && o.Type == r.Type && (r.Type != "TXT" || strings.HasPrefix(o.Value, r.Value[:6]))
			})
			z.add(r)
		}
		// A name that is there already was put there by somebody, so it stays as it is.
		taken := map[string]bool{}
		for _, o := range z.Records {
			taken[o.Name] = true
		}
		for _, r := range more {
			if r.Type == "SRV" {
				z.Records = slices.DeleteFunc(z.Records, func(o core.Record) bool { return o.Name == r.Name && o.Type == r.Type })
			} else if taken[r.Name] {
				continue
			}
			z.add(r)
		}
		return nil
	}); err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE mail_domains SET cert_try = 0 WHERE id = ?`, id) // the names may lead here now
	return err
}

// HasZone tells whether this panel looks after the DNS of a domain.
func (p *Panel) HasZone(ctx context.Context, name string) bool {
	_, err := p.zoneByName(ctx, name)
	return err == nil
}

// Found is a record and what the DNS of the world says about it.
type Found struct {
	core.Record
	State string `json:"state"` // ok, other or none
	Is    string `json:"is,omitempty"`
}

// LookMail asks the DNS for each record.
func (p *Panel) LookMail(ctx context.Context, d MailDomain, recs []core.Record) []Found {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := make([]Found, len(recs))
	var wg sync.WaitGroup
	for i, r := range recs {
		wg.Go(func() { out[i] = lookRecord(ctx, net.DefaultResolver, d.Name, r) })
	}
	wg.Wait()
	return out
}

func lookRecord(ctx context.Context, dns *net.Resolver, domain string, r core.Record) Found {
	name := domain + "."
	if r.Name != "@" {
		name = r.Name + "." + name
	}
	var is []string
	ok := false
	plain := func(s string) string { return strings.ToLower(strings.TrimSuffix(s, ".")) }
	switch r.Type {
	case "MX":
		all, _ := dns.LookupMX(ctx, name)
		for _, m := range all {
			is = append(is, strconv.Itoa(int(m.Pref))+" "+plain(m.Host))
			ok = ok || plain(m.Host) == plain(r.Value)
		}
	case "TXT":
		all, _ := dns.LookupTXT(ctx, name)
		squeeze := func(s string) string { return strings.ReplaceAll(s, " ", "") }
		for _, t := range all {
			if len(t) < 6 || !strings.EqualFold(t[:6], r.Value[:6]) && r.Name != "panel._domainkey" {
				continue // a word of another service
			}
			is = append(is, t)
			// Everybody may choose their own DMARC. It only has to be there.
			ok = ok || squeeze(t) == squeeze(r.Value) || r.Name == "_dmarc"
		}
		if len(is) > 1 && r.Name == "@" {
			ok = false // two of them count as none
		}
	case "SRV":
		_, all, _ := dns.LookupSRV(ctx, "", "", name)
		for _, s := range all {
			v := strconv.Itoa(int(s.Weight)) + " " + strconv.Itoa(int(s.Port)) + " " + plain(s.Target)
			is = append(is, v)
			f, g := strings.Fields(v), strings.Fields(r.Value)
			ok = ok || len(g) == 3 && f[1] == g[1] && f[2] == g[2]
		}
	default:
		kind := "ip4"
		if r.Type == "AAAA" {
			kind = "ip6"
		}
		all, _ := dns.LookupNetIP(ctx, kind, name)
		for _, a := range all {
			is = append(is, a.Unmap().String())
			ok = ok || a.Unmap().String() == r.Value
		}
	}
	f := Found{Record: r, State: "none", Is: strings.Join(is, ", ")}
	if ok {
		f.State = "ok"
	} else if len(is) > 0 {
		f.State = "other"
	}
	return f
}

// certifyMail gets a certificate for those names of a mail domain that lead here. An order is made only when it brings
// something new, because the service allows only a few each week.
func (p *Panel) certifyMail(ctx context.Context, d MailDomain, log func(string)) (err error) {
	defer func() {
		err = readableACME(err)
		bad := ""
		if err != nil {
			bad = encodeText(core.AsError(err).Msg)
		}
		_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE mail_domains SET cert_try = ?, cert_error = ? WHERE id = ?`, p.now(), bad, d.ID)
	}()
	at, err := p.MailPlace(ctx, d)
	if err != nil {
		return err
	}
	c, err := p.Engine(ctx, d.Server)
	if err != nil {
		return err
	}
	names := at.Open
	if len(names) == 0 {
		names = []string{"mail." + d.Name}
	}
	yes, no, err := reaches(ctx, c, names)
	if err != nil {
		return err
	}
	for _, n := range no {
		log(core.Tf("%s does not lead to this server yet.", "%s henüz bu sunucuya gelmiyor.", n).EN)
	}
	if len(yes) == 0 {
		return core.Conflict(core.Tf("The names %s do not lead to this server yet. Add the DNS records; the certificate then follows by itself.", "%s adları henüz bu sunucuya gelmiyor. DNS kayıtlarını ekleyin; sertifika sonra kendiliğinden gelir.", strings.Join(no, ", ")))
	}
	if at.Until > p.now()+30*86400 && !slices.ContainsFunc(yes, func(n string) bool { return !slices.Contains(at.Names, n) }) {
		_, err = p.DB.ExecContext(ctx, `UPDATE mail_domains SET cert_until = ?, cert_names = ? WHERE id = ?`, at.Until, strings.Join(at.Names, " "), d.ID)
		return err
	}
	cert, key, err := p.order(ctx, d.User, d.Server, yes, log)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "mail.cert", map[string]string{"domain": d.Name, "cert": cert, "key": key}, nil, nil); err != nil {
		return err
	}
	until, err := expiry(cert)
	if err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE mail_domains SET cert_until = ?, cert_names = ? WHERE id = ?`, until.Unix(), strings.Join(yes, " "), d.ID)
	return err
}

// CertifyMail is the button for it.
func (p *Panel) CertifyMail(ctx context.Context, u *User, id int64) (int64, error) {
	d, err := p.MailDomain(ctx, u, id)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "mail.cert", d.Name)
	return p.Start(ctx, u, core.Tf("Certificate for the mail of %s", "%s e-postası için sertifika", core.ShowDomain(d.Name)), "/mail/"+itoa(id)+"/dns", func(ctx context.Context, log func(string)) error {
		return p.certifyMail(ctx, d, log)
	})
}

// renewMail looks after the certificates of mail domains: often while a domain is new, later twice a day, and once a day
// whether another of its names leads here by now.
func (p *Panel) renewMail(ctx context.Context) {
	due, err := store.Query(ctx, p.DB, func(scan func(...any) error) (id int64, err error) { return id, scan(&id) },
		`SELECT d.id FROM mail_domains d JOIN users u ON u.id = d.user WHERE u.suspended = 0 AND (
		(d.cert_until = 0 AND d.cert_try < CASE WHEN d.created > ?1 - 172800 THEN ?1 - 600 ELSE ?1 - 21600 END)
		OR (d.cert_until > 0 AND d.cert_try < CASE WHEN d.cert_until < ?1 + 2592000 THEN ?1 - 43200 ELSE ?1 - 86400 END))`, p.now())
	if err != nil {
		slog.Error("certificates for mail not checked", "err", err)
		return
	}
	for _, id := range due {
		all, err := p.mailDomains(ctx, "id = ?", id)
		if err != nil || len(all) == 0 || ctx.Err() != nil {
			continue
		}
		if err := p.certifyMail(ctx, all[0], func(string) {}); err != nil {
			slog.Info("no certificate for mail yet", "domain", all[0].Name, "why", err)
		}
	}
}
