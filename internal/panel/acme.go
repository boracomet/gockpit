package panel

import (
	"cmp"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/store"
	"github.com/boracomet/gockpit/internal/wire"
)

// Certificates come from Let's Encrypt or any other service that speaks ACME.

const letsEncrypt = "https://acme-v02.api.letsencrypt.org/directory"

// acmeClient is ready to order. The account behind it is made the first time.
func (p *Panel) acmeClient(ctx context.Context) (*acme.Client, error) {
	c := &acme.Client{DirectoryURL: letsEncrypt, UserAgent: brand.Bin}
	if d := cmp.Or(os.Getenv("GOCKPIT_ACME_DIRECTORY"), p.Setting(ctx, "acme_directory")); d != "" {
		c.DirectoryURL = d
	}
	if f := os.Getenv("GOCKPIT_ACME_CA"); f != "" { // a test server signs itself
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(raw)
		c.HTTPClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if raw := p.Setting(ctx, "acme_key"); raw != "" {
		text, err := p.Box.Open("settings:acme", raw)
		if err != nil {
			return nil, err
		}
		b, _ := pem.Decode([]byte(text))
		if b == nil {
			return nil, errors.New("the stored ACME key is damaged")
		}
		k, err := x509.ParseECPrivateKey(b.Bytes)
		if err != nil {
			return nil, err
		}
		c.Key = k
	} else {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		text, err := keyPEM(k)
		if err != nil {
			return nil, err
		}
		c.Key = k
		if err := p.SetSetting(ctx, "acme_key", p.Box.Seal("settings:acme", text)); err != nil {
			return nil, err
		}
	}
	if _, err := c.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, err
	}
	return c, nil
}

func keyPEM(k *ecdsa.PrivateKey) (string, error) {
	der, err := x509.MarshalECPrivateKey(k)
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})), err
}

// reaches tells whether a name leads to this server: it puts a word there and looks whether it can read it from outside.
func reaches(ctx context.Context, c *wire.Client, names []string) (yes, no []string, err error) {
	token, value := "check-"+core.Secret(10), core.Secret(10)
	if err := c.Call(ctx, "acme.put", map[string]string{"token": token, "value": value}, nil, nil); err != nil {
		return nil, nil, err
	}
	defer func() {
		_ = c.Call(context.WithoutCancel(ctx), "acme.put", map[string]string{"token": token}, nil, nil)
	}()
	h := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, n := range names {
		ok := false
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+n+"/.well-known/acme-challenge/"+token, nil); err == nil {
			if res, err := h.Do(req); err == nil {
				b, _ := io.ReadAll(io.LimitReader(res.Body, 200))
				_ = res.Body.Close()
				ok = strings.TrimSpace(string(b)) == value
			}
		}
		if ok {
			yes = append(yes, n)
		} else {
			no = append(no, n)
		}
	}
	return yes, no, nil
}

// order gets one certificate for names. Names with a star need the DNS of this panel or the Cloudflare account of user.
// Names in that account are always proved there, so it does not matter where their visitors go.
func (p *Panel) order(ctx context.Context, user, server int64, names []string, log func(string)) (cert, key string, err error) {
	c, err := p.Engine(ctx, server)
	if err != nil {
		return "", "", err
	}
	a, err := p.acmeClient(ctx)
	if err != nil {
		return "", "", err
	}
	o, err := a.AuthorizeOrder(ctx, acme.DomainIDs(names...))
	if err != nil {
		return "", "", err
	}
	for _, u := range o.AuthzURLs {
		z, err := a.GetAuthorization(ctx, u)
		if err != nil {
			return "", "", err
		}
		if z.Status == acme.StatusValid {
			continue
		}
		kind := "http-01"
		_, _, cloud := p.cloudFor(ctx, user, z.Identifier.Value)
		if z.Wildcard || cloud {
			kind = "dns-01"
		}
		i := slices.IndexFunc(z.Challenges, func(c *acme.Challenge) bool { return c.Type == kind })
		if i < 0 {
			return "", "", errors.New("no challenge of type " + kind)
		}
		ch := z.Challenges[i]
		log("› " + z.Identifier.Value)
		undo := func() {}
		if kind == "dns-01" {
			value, err := a.DNS01ChallengeRecord(ch.Token)
			if err != nil {
				return "", "", err
			}
			if cloud {
				undo, err = p.cloudWord(ctx, user, z.Identifier.Value, value)
			} else {
				undo, err = p.dnsWord(ctx, z.Identifier.Value, value)
			}
			if err != nil {
				return "", "", err
			}
		} else {
			value, err := a.HTTP01ChallengeResponse(ch.Token)
			if err != nil {
				return "", "", err
			}
			if err := c.Call(ctx, "acme.put", map[string]string{"token": ch.Token, "value": value}, nil, nil); err != nil {
				return "", "", err
			}
			all := []*wire.Client{c}
			for _, id := range p.oldServers(ctx, server) { // the name may still lead there
				if old, err := p.Engine(ctx, id); err == nil && old.Call(ctx, "acme.put", map[string]string{"token": ch.Token, "value": value}, nil, nil) == nil {
					all = append(all, old)
				}
			}
			undo = func() {
				for _, c := range all {
					_ = c.Call(context.WithoutCancel(ctx), "acme.put", map[string]string{"token": ch.Token}, nil, nil)
				}
			}
		}
		_, err = a.Accept(ctx, ch)
		if err == nil {
			_, err = a.WaitAuthorization(ctx, u)
		}
		undo()
		if err != nil {
			return "", "", err
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: names}, crypto.Signer(k))
	if err != nil {
		return "", "", err
	}
	at := o.URI
	if o, err = a.WaitOrder(ctx, at); err != nil {
		return "", "", err
	}
	chain, _, err := a.CreateOrderCert(ctx, o.FinalizeURL, csr, true)
	if err != nil {
		// A service that needs a moment does not always repeat the address of the order, and then the library loses it.
		if o, again := a.WaitOrder(ctx, at); again == nil && o.CertURL != "" {
			chain, err = a.FetchCert(ctx, o.CertURL, true)
		}
	}
	if err != nil {
		return "", "", err
	}
	var b strings.Builder
	for _, der := range chain {
		if err := pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
			return "", "", err
		}
	}
	key, err = keyPEM(k)
	return b.String(), key, err
}

// dnsWord shows a word in the DNS for a moment, which proves that a name with a star is ours.
func (p *Panel) dnsWord(ctx context.Context, name, value string) (func(), error) {
	for at := name; strings.Contains(at, "."); _, at, _ = strings.Cut(at, ".") {
		z, err := p.zoneByName(ctx, at)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		root, err := p.Root(ctx)
		if err != nil {
			return nil, err
		}
		short := strings.TrimSuffix(strings.TrimSuffix("_acme-challenge."+name, at), ".")
		if err := p.changeZone(ctx, root, z.ID, "dns.acme", func(z *Zone) error {
			z.add(core.Record{Name: short, Type: "TXT", Value: value, TTL: 60})
			return nil
		}); err != nil {
			return nil, err
		}
		time.Sleep(3 * time.Second)
		// The word has to be known everywhere, whichever name server is asked.
		for range 5 {
			if all := p.Answers(ctx, z); len(all) == 1 || !slices.ContainsFunc(all, func(a Answer) bool { return a.Serial != 0 && !a.Same }) {
				break
			}
			time.Sleep(2 * time.Second)
		}
		return func() {
			_ = p.changeZone(context.WithoutCancel(ctx), root, z.ID, "dns.acme", func(z *Zone) error {
				z.Records = slices.DeleteFunc(z.Records, func(r core.Record) bool { return r.Name == short && r.Value == value })
				return nil
			})
		}, nil
	}
	return nil, core.Conflict(core.Tf("*.%s needs the DNS of %s on this panel, or a linked Cloudflare account that has it.", "*.%s için %s DNS'i bu panelde ya da bağlı bir Cloudflare hesabında olmalı.", name, name))
}

// readableACME turns the answers of the service into sentences.
func readableACME(err error) error {
	var ce *core.Error
	if err == nil || errors.As(err, &ce) {
		return err
	}
	why := err.Error()
	var ae *acme.AuthorizationError
	var oe *acme.Error
	if errors.As(err, &ae) && len(ae.Errors) > 0 {
		err = ae.Errors[0]
	}
	if errors.As(err, &oe) {
		why = oe.Detail
	}
	return &core.Error{Status: 502, Code: "acme", Msg: core.Tf("The certificate could not be made: %s", "Sertifika alınamadı: %s", why)}
}

// certify gets a trusted certificate for a site. Names that do not lead here yet are left out and tried again later.
func (p *Panel) certify(ctx context.Context, s *Site, log func(string)) (err error) {
	if log == nil {
		log = func(string) {}
	}
	done, err := p.writing(ctx, s.User)
	if err != nil {
		return err // it is tried again by itself
	}
	defer done()
	defer func() {
		err = readableACME(err)
		bad := ""
		if err != nil {
			bad = encodeText(core.AsError(err).Msg)
		}
		_, _ = p.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE sites SET cert_try = ?, cert_error = ? WHERE id = ?`, p.now(), bad, s.ID)
	}()
	c, err := p.Engine(ctx, s.Server)
	if err != nil {
		return err
	}
	var plain, stars, sure []string
	for _, n := range s.Names() {
		if strings.HasPrefix(n, "*.") {
			stars = append(stars, n)
		} else if _, _, cloud := p.cloudFor(ctx, s.User, n); cloud {
			sure = append(sure, n)
		} else {
			plain = append(plain, n)
		}
	}
	yes, no, err := reaches(ctx, c, plain)
	if err != nil {
		return err
	}
	yes = append(sure, yes...)
	away := core.Text{}
	if len(no) > 0 {
		var i engine.Info
		_ = c.Call(ctx, "sys.info", struct{}{}, &i, nil)
		where := strings.Join(i.IPs, ", ")
		away = core.Tf("%s does not lead to this server yet. Point its DNS to %s; the certificate then follows by itself.", "%s henüz bu sunucuya gelmiyor. DNS'ini %s adresine yönlendirin; sertifika sonra kendiliğinden gelir.", strings.Join(no, ", "), where)
		log(away.EN)
	}
	if !slices.Contains(yes, s.Domain) {
		return core.Conflict(away)
	}
	cert, key, err := p.order(ctx, s.User, s.Server, append(yes, stars...), log)
	if err != nil {
		return err
	}
	if err := c.Call(ctx, "cert.put", map[string]any{"id": s.ID, "cert": cert, "key": key}, nil, nil); err != nil {
		return err
	}
	until, err := expiry(cert)
	if err != nil {
		return err
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE sites SET cert_until = ? WHERE id = ?`, until.Unix(), s.ID); err != nil {
		return err
	}
	if len(no) > 0 {
		return core.Conflict(away)
	}
	return nil
}

func encodeText(t core.Text) string { return strings.TrimSuffix(t.EN+"\n"+t.TR+"\n"+t.Of, "\n") }

func decodeText(s string) *core.Text {
	if s == "" {
		return nil
	}
	en, tr, _ := strings.Cut(s, "\n")
	tr, of, _ := strings.Cut(tr, "\n")
	return &core.Text{EN: en, TR: tr, Of: of}
}

func expiry(cert string) (time.Time, error) {
	b, _ := pem.Decode([]byte(cert))
	if b == nil {
		return time.Time{}, errors.New("no certificate")
	}
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return time.Time{}, err
	}
	return c.NotAfter, nil
}

// Certify is the button on the page of a site.
func (p *Panel) Certify(ctx context.Context, u *User, id int64) (int64, error) {
	s, err := p.Site(ctx, u, id)
	if err != nil {
		return 0, err
	}
	p.Audit(ctx, u, "cert.get", s.Domain)
	return p.Start(ctx, u, core.Tf("Certificate for %s", "%s için sertifika", s.Title()), siteLink(id)+"/ssl", func(ctx context.Context, log func(string)) error {
		if s.Cert != "acme" {
			if _, err := p.EditSite(ctx, u, id, func(s *Site) error { s.Cert = "acme"; return nil }); err != nil {
				return err
			}
			return nil // the change orders the certificate itself
		}
		return p.certify(ctx, &s, log)
	})
}

// OwnCert puts in a certificate somebody bought.
func (p *Panel) OwnCert(ctx context.Context, u *User, id int64, cert, key string) error {
	cert, key = strings.TrimSpace(cert)+"\n", strings.TrimSpace(key)+"\n"
	if err := p.Ask(ctx, u, id, "cert.put", map[string]any{"cert": cert, "key": key}, nil); err != nil {
		return err
	}
	until, err := expiry(cert)
	if err != nil {
		return err
	}
	if _, err := p.EditSite(ctx, u, id, func(s *Site) error { s.Cert = "own"; return nil }); err != nil {
		return err
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE sites SET cert_until = ?, cert_error = '' WHERE id = ?`, until.Unix(), id)
	return err
}

// renew looks after certificates that are missing or end soon.
func (p *Panel) renew(ctx context.Context) {
	now := p.now()
	due, err := store.Query(ctx, p.DB, scanSite, `SELECT `+siteCols+` WHERE u.suspended = 0 AND ((s.cert_until = 0 AND s.cert_try < CASE WHEN s.created > ?1 - 172800 THEN ?1 - 600 ELSE ?1 - 21600 END)
		OR (s.cert_until > 0 AND (s.cert_until < ?1 + 2592000 OR s.cert_error <> '') AND s.cert_try < ?1 - 43200))`, now)
	if err != nil {
		slog.Error("certificates not checked", "err", err)
		return
	}
	for _, s := range due {
		if s.Cert != "acme" || ctx.Err() != nil {
			continue
		}
		if err := p.certify(ctx, &s, nil); err != nil {
			slog.Info("no certificate yet", "site", s.Domain, "why", err)
		}
	}
	p.renewMail(ctx)
	for _, s := range must(p.Servers(ctx)) {
		if s.Joined {
			p.renewServer(ctx, s.ID)
		}
	}
	p.renewAddresses(ctx)
}

func must[T any](v T, _ error) T { return v }

// renewServer keeps the certificate of a server itself fresh once it has a public name.
func (p *Panel) renewServer(ctx context.Context, id int64) {
	key := "hostcert:" + itoa(id)
	host := p.Setting(ctx, "hostname:"+itoa(id))
	if host == "" {
		return
	}
	last := strings.Fields(p.Setting(ctx, key)) // name, end, last try
	if len(last) == 3 && last[0] == host && (atoi(last[1]) > p.now()+30*86400 || atoi(last[2]) > p.now()-6*3600) {
		return
	}
	if err := p.certifyServer(ctx, id, host); err != nil {
		slog.Info("no certificate for the server yet", "name", host, "why", err)
		_ = p.SetSetting(ctx, key, host+" 0 "+itoa(p.now()))
	}
}

func (p *Panel) certifyServer(ctx context.Context, id int64, host string) error {
	c, err := p.Engine(ctx, id)
	if err != nil {
		return err
	}
	yes, _, err := reaches(ctx, c, []string{host})
	if err != nil {
		return err
	}
	if len(yes) == 0 {
		return core.Conflict(core.Tf("%s does not lead to this server yet.", "%s henüz bu sunucuya gelmiyor.", host))
	}
	cert, key, err := p.order(ctx, 0, id, []string{host}, func(string) {})
	if err != nil {
		return readableACME(err)
	}
	if err := c.Call(ctx, "sys.cert", map[string]string{"cert": cert, "key": key}, nil, nil); err != nil {
		return err
	}
	if id == 1 {
		// The panel itself uses it too. It looks at the files again for every new visitor.
		if err := errors.Join(putFile(filepath.Join(p.Dir, "panel.key"), key), putFile(filepath.Join(p.Dir, "panel.crt"), cert)); err != nil {
			return err
		}
	}
	until, err := expiry(cert)
	if err != nil {
		return err
	}
	return p.SetSetting(ctx, "hostcert:"+itoa(id), host+" "+itoa(until.Unix())+" "+itoa(p.now()))
}

func putFile(path, text string) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
