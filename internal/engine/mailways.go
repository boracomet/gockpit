package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// The ways letters take: out through another server, to the mailboxes at another provider, over this server while the main
// one is away, and a copy of everything.

// The password for another server only goes through these two services of Postfix. They speak to nobody who cannot prove
// the name with a certificate, and no other delivery knows the passwords.
const (
	outService  = brand.Bin + "-out"  // STARTTLS
	outsService = brand.Bin + "-outs" // encrypted at once
)

// waysMaps are the tables of Postfix about it, next to the ones of applyMail.
var waysMaps = []string{"out", "out_keys", "copies", "spare", "spare_to", "spare_ask"}

func waysSettings() []string {
	at := func(name string) string { return "texthash:" + postfixDir + "/" + name }
	return []string{
		"sender_dependent_default_transport_maps = " + at("out"),
		// Only for mail that comes in. By the sender alone nobody can tell who wrote a letter, so copies of what goes out are
		// asked for where the sender is known: see copyFor.
		"recipient_bcc_maps = " + at("copies"),
		"relay_domains = " + at("spare"), "transport_maps = " + at("lists") + ", " + at("spare_to"),
		// A spare server asks the main one whether an address exists, and takes the letter when it gets no answer.
		"unverified_recipient_reject_code = 550", "unverified_recipient_defer_code = 250",
		"maximal_queue_lifetime = 5d", "bounce_queue_lifetime = 1d", "delay_warning_time = 6h",
	}
}

func waysServices(ctx context.Context) error {
	for name, wrap := range map[string]string{outService: "no", outsService: "yes"} {
		at := name + "/unix"
		if err := run(ctx, "postconf", "-M", at+"="+name+" unix - - y - - smtp"); err != nil {
			return err
		}
		if err := run(ctx, "postconf", "-P", at+"/syslog_name=postfix/out", at+"/smtp_tls_wrappermode="+wrap, at+"/smtp_tls_security_level=secure", at+"/smtp_tls_servername=hostname", at+"/smtp_tls_CAfile=/etc/ssl/certs/ca-certificates.crt",
			at+"/smtp_sasl_auth_enable=yes", at+"/smtp_sasl_password_maps=texthash:"+postfixDir+"/out_keys", at+"/smtp_sender_dependent_authentication=yes", at+"/smtp_sasl_security_options=noanonymous"); err != nil {
			return err
		}
	}
	return nil
}

func outPlace(o core.MailOut) string { return "[" + o.Host + "]:" + strconv.Itoa(o.Port) }

// outWay is how Postfix writes it.
func outWay(o core.MailOut) string {
	switch {
	case !o.Set():
		return "smtp:"
	case o.Port == 465:
		return outsService + ":" + outPlace(o)
	case o.User == "":
		return "smtp:" + outPlace(o)
	}
	return outService + ":" + outPlace(o)
}

// ways fills the tables. Everything a person typed is checked here once more.
func ways(m core.MailState) (files map[string]string, standard string, err error) {
	files = map[string]string{}
	for _, n := range waysMaps {
		files[n] = ""
	}
	key := func(to string, o core.MailOut) {
		if o.User != "" {
			files["out_keys"] += to + " " + o.User + ":" + o.Password + "\n"
		}
	}
	if err := m.Out.Check(); err != nil {
		return nil, "", err
	}
	if standard = "smtp"; m.Out.Set() {
		standard = outWay(m.Out)
		key(outPlace(m.Out), m.Out)
	}
	for _, d := range m.Domains {
		w := d.Ways
		if err := w.Check(d.Name); err != nil {
			return nil, "", err
		}
		if w.Out.Set() || w.Out.Straight && m.Out.Set() {
			files["out"] += "@" + d.Name + " " + outWay(w.Out) + "\n"
			key("@"+d.Name, w.Out)
		}
		if w.Copy != "" && w.Where == core.MailHere {
			files["copies"] += "@" + d.Name + " " + w.Copy + "\n"
		}
		if w.Where == core.MailSpare {
			files["spare"] += d.Name + " ok\n"
			files["spare_ask"] += d.Name + " reject_unverified_recipient\n"
			if w.Main != "" {
				files["spare_to"] += d.Name + " relay:[" + w.Main + "]\n"
			}
		}
	}
	return files, standard, nil
}

// applyWays makes it true. Postfix reads it again with everything else.
func (e *Engine) applyWays(ctx context.Context, m core.MailState) error {
	files, standard, err := ways(m)
	if err != nil {
		return err
	}
	for _, name := range waysMaps {
		mode, group := os.FileMode(0o640), groupOf("postfix")
		if name == "out_keys" {
			mode, group = 0o600, 0
		}
		changed, err := writeFor(postfixDir+"/"+name, files[name], mode, group)
		if err != nil {
			return err
		}
		if changed {
			e.staleMail("postfix")
		}
	}
	if now, err := output(ctx, "postconf", "-h", "default_transport"); err != nil || strings.TrimSpace(now) != standard {
		if err := run(ctx, "postconf", "-e", "default_transport = "+standard); err != nil {
			return err
		}
		e.staleMail("postfix")
	}
	return nil
}

// Speaking to servers that a person names

var shared = netip.MustParsePrefix("100.64.0.0/10")

// reach connects to a mail server. Without inside it has to be on the internet: a customer must not look around in the
// network of the server this way. The address is checked when it is used, so a name cannot change in between.
func reach(ctx context.Context, field, host string, port int, inside bool) (net.Conn, error) {
	closed := errors.New("not on the internet")
	d := net.Dialer{Timeout: 15 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		p, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		a := p.Addr().Unmap()
		if a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() || !inside && (a.IsPrivate() || shared.Contains(a) || !a.IsGlobalUnicast()) {
			return closed
		}
		return nil
	}}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	switch {
	case err == nil:
		return c, nil
	case errors.Is(err, closed):
		return nil, core.Bad(field, core.T("This server is not on the internet. Only an administrator can use one from the own network.", "Bu sunucu internette değil. Kendi ağınızdaki bir sunucuyu yalnızca yönetici kullanabilir."))
	}
	return nil, core.Bad(field, core.Tf("%s does not answer at port %d. Look at the name again.", "%s, %d numaralı bağlantı noktasından yanıt vermiyor. Adına yeniden bakın.", host, port)).With(err)
}

// notProven explains why a certificate was not taken.
func notProven(field, host string, err error) error {
	var name x509.HostnameError
	if errors.As(err, &name) && name.Certificate != nil && len(name.Certificate.DNSNames) > 0 {
		return core.Bad(field, core.Tf("This server proves another name: %s. Write that one instead of %s.", "Bu sunucu başka bir ad kanıtlıyor: %s. %s yerine onu yazın.", core.Clip(name.Certificate.DNSNames[0], 200), host)).With(err)
	}
	return core.Bad(field, core.Tf("%s cannot prove its name with a certificate, so the password was not sent.", "%s adını bir sertifikayla kanıtlayamıyor, bu yüzden parola gönderilmedi.", host)).With(err)
}

// loginAuth is what some servers want instead of PLAIN.
type loginAuth struct{ user, password string }

func (a loginAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("not encrypted")
	}
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(from []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if strings.HasPrefix(strings.ToLower(string(from)), "user") {
		return []byte(a.user), nil
	}
	return []byte(a.password), nil
}

// tryOut speaks to a server the way Postfix will, but sends nothing.
func tryOut(ctx context.Context, o core.MailOut, inside bool) error {
	if err := o.Check(); err != nil {
		return err
	}
	if !o.Set() {
		return core.Bad("host", core.T("Write the name of the server.", "Sunucunun adını yazın."))
	}
	if !inside && (o.User == "" || o.Port != 25 && o.Port != 465 && o.Port != 587 && o.Port != 2525) {
		return core.Bad("user", core.T("Write the user name and the password that the other server gave you.", "Öteki sunucunun size verdiği kullanıcı adını ve parolayı yazın."))
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	raw, err := reach(ctx, "host", o.Host, o.Port, inside)
	if err != nil {
		return err
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(40 * time.Second))
	set := &tls.Config{ServerName: o.Host, MinVersion: tls.VersionTLS12}
	conn := raw
	if o.Port == 465 {
		s := tls.Client(raw, set)
		if err := s.HandshakeContext(ctx); err != nil {
			return notProven("host", o.Host, err)
		}
		conn = s
	}
	strange := func(err error) error {
		return core.Bad("host", core.Tf("%s does not answer like a mail server.", "%s bir posta sunucusu gibi yanıt vermiyor.", o.Host)).With(err)
	}
	c, err := smtp.NewClient(conn, o.Host)
	if err != nil {
		return strange(err)
	}
	name, _ := os.Hostname()
	if err := c.Hello(name); err != nil {
		return strange(err)
	}
	if o.User == "" {
		return nil
	}
	if o.Port != 465 {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return core.Bad("port", core.T("This server does not encrypt here, so the password was not sent. Try another port.", "Bu sunucu burada şifreleme yapmıyor, bu yüzden parola gönderilmedi. Başka bir bağlantı noktası deneyin."))
		}
		if err := c.StartTLS(set); err != nil {
			return notProven("host", o.Host, err)
		}
	}
	var auth smtp.Auth = loginAuth{o.User, o.Password}
	if _, how := c.Extension("AUTH"); strings.Contains(" "+strings.ToUpper(how)+" ", " PLAIN ") {
		auth = smtp.PlainAuth("", o.User, o.Password, o.Host)
	}
	if err := c.Auth(auth); err != nil {
		var said *textproto.Error
		if errors.As(err, &said) {
			return core.Bad("password", core.Tf("The other server does not take this user name or password. It says: %s", "Öteki sunucu bu kullanıcı adını ya da parolayı kabul etmiyor. Dediği: %s", core.Clip(said.Msg, 300))).With(err)
		}
		return strange(err)
	}
	_ = c.Quit()
	return nil
}

func (e *Engine) waysOps() {
	add(e, "mail.try_out", func(ctx context.Context, in struct {
		core.MailOut
		Inside bool `json:"inside"`
	}, log func(string)) (any, error) {
		if err := tryOut(ctx, in.MailOut, in.Inside); err != nil {
			return nil, err
		}
		// Postfix needs a part of its own to sign in somewhere. Servers set up earlier do not have it.
		if found, _ := filepath.Glob("/usr/lib/*/sasl2/libplain.so*"); len(found) == 0 && in.User != "" {
			return nil, e.aptGet(ctx, log, "install", "--no-install-recommends", "libsasl2-modules")
		}
		return nil, nil
	})
}
