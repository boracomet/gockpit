package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

func (e *Engine) services() {
	e.cronOps()
	e.backups()
	e.firewall()
	e.updates()
	e.queue()
	add(e, "dns.apply", func(ctx context.Context, in struct{ Zones []core.Zone }, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, applyDNS(ctx, in.Zones)
	})
	add(e, "dns.ds", func(ctx context.Context, in Named, _ func(string)) (any, error) {
		d, err := core.Domain("name", in.Name)
		if err != nil {
			return nil, err
		}
		keys, _ := filepath.Glob("/var/cache/bind/K" + d + ".+*.key")
		out := []string{}
		for _, k := range keys {
			if s, err := output(ctx, "dnssec-dsfromkey", "-2", k); err == nil && s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	})
	add(e, "mail.apply", func(ctx context.Context, in core.MailState, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, applyMail(ctx, in)
	})
	add(e, "mail.clear", func(ctx context.Context, in struct{ Boxes, Domains []string }, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, clearMail(ctx, in.Boxes, in.Domains)
	})
	add(e, "mail.usage", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		m := map[string]int64{}
		s, _ := output(ctx, "du", "-k", "--max-depth=2", vmail)
		for l := range strings.Lines(s) {
			if f := strings.Fields(l); len(f) == 2 && strings.HasPrefix(f[1], vmail+"/") {
				if domain, name, ok := strings.Cut(strings.TrimPrefix(f[1], vmail+"/"), "/"); ok && !strings.Contains(name, "/") && domain != "" {
					n, _ := strconv.ParseInt(f[0], 10, 64)
					m[name+"@"+domain] = n << 10
				}
			}
		}
		return m, nil
	})
	add(e, "mail.dkim", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		keys, err := load[map[string]string]("mail", "dkim")
		if err != nil {
			keys = map[string]string{}
		}
		return keys, nil
	})
	add(e, "sys.cert", func(ctx context.Context, in struct{ Cert, Key string }, _ func(string)) (any, error) {
		return nil, e.serverCert(ctx, in.Cert, in.Key)
	})
	add(e, "ftp.apply", func(ctx context.Context, in struct{ Users []core.FTPUser }, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, applyFTP(ctx, in.Users)
	})
	add(e, "sys.hash", func(ctx context.Context, in struct{ Password string }, _ func(string)) (any, error) {
		if len(in.Password) < 8 || strings.ContainsAny(in.Password, "\r\n\x00") {
			return nil, core.Bad("password", core.T("Use at least 8 characters.", "En az 8 karakter kullanın."))
		}
		var b strings.Builder
		err := cmd{name: "openssl", args: []string{"passwd", "-6", "-stdin"}, in: strings.NewReader(in.Password + "\n"), out: &b}.run(ctx)
		return strings.TrimSpace(b.String()), err
	})
	add(e, "waf.log", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		return lastLines("/var/log/modsec_audit.log", 200), nil
	})
}

// afterMariaDB does what mariadb-secure-installation asks for.
func (e *Engine) afterMariaDB(ctx context.Context, log func(string)) error {
	if err := systemctl(ctx, "enable", "--now", "mariadb.service"); err != nil {
		return err
	}
	return mariadb(ctx, "DELETE FROM mysql.global_priv WHERE User=''; DROP DATABASE IF EXISTS test; DELETE FROM mysql.db WHERE Db='test' OR Db='test\\_%'; FLUSH PRIVILEGES;", nil)
}

// wafRules is what ModSecurity reads. The OWASP rules know nothing newer than HTTP/2 and would refuse every visit over
// HTTP/3. There nginx also has the name of the site only from the address, so a missing Host header says nothing.
const wafRules = `SecRuleEngine On
SecRequestBodyAccess On
SecRequestBodyLimit 1073741824
SecRequestBodyNoFilesLimit 1048576
SecRequestBodyLimitAction ProcessPartial
SecRequestBodyJsonDepthLimit 512
SecResponseBodyAccess Off
SecPcreMatchLimit 100000
SecPcreMatchLimitRecursion 100000
SecTmpDir /tmp/
SecDataDir /tmp/
SecAuditEngine RelevantOnly
SecAuditLogRelevantStatus "^(?:5|4(?!04))"
SecAuditLogParts AHZ
SecAuditLogType Serial
SecAuditLog /var/log/modsec_audit.log
Include /etc/modsecurity/crs/crs-setup.conf
SecAction "id:10443,phase:1,pass,nolog,t:none,setvar:'tx.allowed_http_versions=HTTP/1.0 HTTP/1.1 HTTP/2 HTTP/2.0 HTTP/3 HTTP/3.0'"
SecRule REQUEST_PROTOCOL "@beginsWith HTTP/3" "id:10444,phase:1,pass,nolog,t:none,ctl:ruleRemoveById=920280"
Include /etc/modsecurity/crs/REQUEST-900-EXCLUSION-RULES-BEFORE-CRS.conf
Include /usr/share/modsecurity-crs/rules/*.conf
Include /etc/modsecurity/crs/RESPONSE-999-EXCLUSION-RULES-AFTER-CRS.conf
`

func (e *Engine) afterWAF(ctx context.Context, log func(string)) error {
	if _, err := write(brand.Etc+"/modsecurity.conf", wafRules, 0o644); err != nil {
		return err
	}
	if err := run(ctx, "nginx", "-t"); err != nil || front() != "nginx" {
		return err
	}
	return systemctl(ctx, "restart", "nginx.service")
}

// DNS

var recordTypes = []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA"}

func applyDNS(ctx context.Context, zones []core.Zone) error {
	if !exists("/usr/sbin/named") {
		return core.Conflict(core.T("DNS is not installed on this server.", "Bu sunucuda DNS kurulu değil."))
	}
	const dir = "/var/lib/bind/panel"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	st := &steps{changed: map[string]bool{}}
	var conf strings.Builder
	conf.WriteString("// Written by the panel. Changes in this file are lost.\n")
	keep := []string{}
	for _, z := range zones {
		name, err := core.Domain("name", z.Name)
		if err != nil {
			return err
		}
		text, err := ZoneFile(z)
		if err != nil {
			st.back()
			return err
		}
		path := dir + "/" + name + ".db"
		keep = append(keep, path)
		// The serial only moves when something changed.
		old, _ := os.ReadFile(path)
		if reSerial.ReplaceAllString(string(old), "SOA_SERIAL") != text {
			withSerial := strings.Replace(text, "SOA_SERIAL", strconv.FormatInt(time.Now().Unix(), 10)+" ; serial", 1)
			if err := st.put(path, withSerial, 0o644); err != nil {
				return err
			}
			if err := run(ctx, "named-checkzone", "-q", name, path); err != nil {
				said, _ := output(ctx, "named-checkzone", name, path)
				st.back()
				return core.Bad("records", core.Tf("The records of %s do not fit together: %s", "%s kayıtları birbirine uymuyor: %s", name, said))
			}
		}
		fmt.Fprintf(&conf, "zone %q { type primary; file %q; allow-transfer { none; };", name, path)
		if z.DNSSEC {
			conf.WriteString(" dnssec-policy default; inline-signing yes;")
		}
		conf.WriteString(" };\n")
	}
	if err := st.put("/etc/bind/panel.conf", conf.String(), 0o644); err != nil {
		return err
	}
	if err := run(ctx, "named-checkconf"); err != nil {
		st.back()
		return err
	}
	all, _ := filepath.Glob(dir + "/*.db")
	for _, f := range all {
		if !slices.Contains(keep, f) {
			if err := drop(f, f+".signed", f+".signed.jnl", f+".jbk"); err != nil {
				return err
			}
		}
	}
	// inline-signing writes next to the zone file.
	if u, err := user.Lookup("bind"); err == nil {
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		if err := os.Chown(dir, uid, gid); err != nil {
			return err
		}
	}
	return systemctl(ctx, "reload-or-restart", "named.service")
}

var reSerial = regexp.MustCompile(`[0-9]+ ; serial`)

// ZoneFile writes the records of a zone the way BIND reads them. SOA_SERIAL stands for the number of the version.
func ZoneFile(z core.Zone) (string, error) {
	var b strings.Builder
	ns := "ns1." + z.Name + "."
	for _, r := range z.Records {
		if r.Type == "NS" && (r.Name == "@" || r.Name == "") {
			ns = dot(r.Value)
			break
		}
	}
	fmt.Fprintf(&b, "$ORIGIN %s.\n$TTL 3600\n@ IN SOA %s hostmaster.%s. (\n\tSOA_SERIAL\n\t7200 3600 1209600 3600 )\n", z.Name, ns, z.Name)
	for _, r := range z.Records {
		line, err := recordLine(r)
		if err != nil {
			return "", err
		}
		b.WriteString(line + "\n")
	}
	return b.String(), nil
}

func dot(s string) string { return strings.TrimSuffix(s, ".") + "." }

var (
	reRecord = regexp.MustCompile(`^(@|\*|(\*\.)?[a-z0-9_]([a-z0-9_.-]{0,200}[a-z0-9_])?)$`)
	reHost   = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_.-]{0,250}[a-z0-9])?\.?$`)
	reSRV    = regexp.MustCompile(`^[0-9]{1,5} [0-9]{1,5} [a-z0-9_.-]{1,250}$`)
	reCAA    = regexp.MustCompile(`^(0|128) (issue|issuewild|iodef) "[A-Za-z0-9 .:;=@/_-]{0,200}"$`)
)

func recordLine(r core.Record) (string, error) {
	name := strings.ToLower(strings.TrimSpace(r.Name))
	if name == "" {
		name = "@"
	}
	bad := core.Bad("value", core.Tf("The value of the %s record %s is not right.", "%[2]s adlı %[1]s kaydının değeri doğru değil.", r.Type, name))
	if !reRecord.MatchString(name) || strings.Contains(name, "..") {
		return "", core.Bad("name", core.Tf("%q cannot be the name of a record.", "%q bir kayıt adı olamaz.", r.Name))
	}
	if !slices.Contains(recordTypes, r.Type) {
		return "", core.Bad("type", core.T("This type of record is not supported.", "Bu kayıt türü desteklenmiyor."))
	}
	ttl := r.TTL
	if ttl == 0 {
		ttl = 3600
	}
	ttl = min(max(ttl, 60), 604800)
	v := strings.TrimSpace(r.Value)
	switch r.Type {
	case "A", "AAAA":
		ip, err := core.Net("value", v)
		if err != nil || strings.Contains(ip, "/") || (r.Type == "A") == strings.Contains(ip, ":") {
			return "", bad
		}
		v = ip
	case "CNAME", "NS":
		if v = strings.ToLower(v); v != "@" {
			if !reHost.MatchString(v) {
				return "", bad
			}
			v = dot(v)
		}
	case "MX":
		if v = strings.ToLower(v); !reHost.MatchString(v) {
			return "", bad
		}
		v = strconv.Itoa(min(max(r.Prio, 0), 65535)) + " " + dot(v)
	case "SRV":
		if v = strings.ToLower(v); !reSRV.MatchString(v) {
			return "", bad
		}
		v = strconv.Itoa(min(max(r.Prio, 0), 65535)) + " " + dot(v)
	case "CAA":
		if !reCAA.MatchString(v) {
			return "", bad
		}
	case "TXT":
		v = strings.Trim(v, `"`)
		if v == "" || len(v) > 4000 || strings.ContainsFunc(v, func(c rune) bool { return c < 32 || c > 126 }) {
			return "", bad
		}
		var parts []string
		for len(v) > 0 {
			n := min(len(v), 250)
			parts = append(parts, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v[:n])+`"`)
			v = v[n:]
		}
		v = strings.Join(parts, " ")
	}
	return fmt.Sprintf("%s %d IN %s %s", name, ttl, r.Type, v), nil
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
	if _, err := write("/etc/bind/named.conf.local", "include \"/etc/bind/panel.conf\";\n", 0o644); err != nil {
		return err
	}
	if err := applyDNS(ctx, nil); err != nil {
		return err
	}
	return systemctl(ctx, "enable", "--now", "named.service")
}

// FTP

func (e *Engine) afterFTP(ctx context.Context, log func(string)) error {
	for name, v := range map[string]string{"ChrootEveryone": "yes", "NoAnonymous": "yes", "PAMAuthentication": "no", "UnixAuthentication": "no", "MinUID": "1000", "TLS": "1", "PassivePortRange": "40110 40210", "MaxClientsPerIP": "10", "DontResolve": "yes", "Umask": "133 022", "MaxClientsNumber": "200", "PureDB": "/etc/pure-ftpd/pureftpd.pdb"} {
		if _, err := write("/etc/pure-ftpd/conf/"+name, v+"\n", 0o644); err != nil {
			return err
		}
	}
	_ = os.Symlink("../conf/PureDB", "/etc/pure-ftpd/auth/50pure")
	if err := sharedCert(ctx); err != nil {
		return err
	}
	if err := applyFTP(ctx, nil); err != nil {
		return err
	}
	return systemctl(ctx, "enable", "pure-ftpd.service")
}

// sharedCert gives the certificate of the server itself to the programs that want it in their own place.
// serverCert puts in the certificate of the server itself. Nginx, mail and FTP all use it.
func (e *Engine) serverCert(ctx context.Context, cert, key string) error {
	if err := pair(cert, key); err != nil {
		return core.Bad("cert", core.T("The certificate and the key do not belong together, or one of them is incomplete.", "Sertifika ile anahtar birbirine ait değil ya da biri eksik.")).With(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	st := &steps{changed: map[string]bool{}}
	err := errors.Join(st.put(certDir(0)+"/key.pem", key, 0o600), st.put(certDir(0)+"/full.pem", cert, 0o644))
	if err != nil {
		st.back()
		return err
	}
	if exists("/usr/sbin/pure-ftpd") {
		if err := sharedCert(ctx); err != nil {
			return err
		}
		_ = systemctl(ctx, "try-restart", "pure-ftpd.service")
	}
	for _, u := range []string{"postfix.service", "dovecot.service"} {
		_ = systemctl(ctx, "try-reload-or-restart", u)
	}
	return e.reloadWeb(ctx)
}

func sharedCert(ctx context.Context) error {
	key, err := os.ReadFile(certDir(0) + "/key.pem")
	if err != nil {
		return err
	}
	cert, err := os.ReadFile(certDir(0) + "/full.pem")
	if err != nil {
		return err
	}
	_, err = write("/etc/ssl/private/pure-ftpd.pem", string(key)+string(cert), 0o600)
	return err
}

func applyFTP(ctx context.Context, users []core.FTPUser) error {
	if !exists("/usr/sbin/pure-ftpd") {
		return core.Conflict(core.T("FTP is not installed on this server.", "Bu sunucuda FTP kurulu değil."))
	}
	var b strings.Builder
	for _, u := range users {
		if err := core.LoginName("name", u.Name); err != nil {
			return err
		}
		if _, err := owned(u.Account); err != nil {
			return err
		}
		uid, gid, err := idsOf(u.Account)
		if err != nil {
			return err
		}
		p, err := core.PlainPath("path", u.Path)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(u.Hash, "$6$") || strings.ContainsAny(u.Hash, ":\n") {
			return core.Bad("password", core.T("This password cannot be used.", "Bu parola kullanılamaz."))
		}
		fmt.Fprintf(&b, "%s:%s:%d:%d::%s/./::::::::::::\n", u.Name, u.Hash, uid, gid, filepath.Join(home(u.Account), p))
	}
	if _, err := write("/etc/pure-ftpd/pureftpd.passwd", b.String(), 0o600); err != nil {
		return err
	}
	if err := run(ctx, "pure-pw", "mkdb", "/etc/pure-ftpd/pureftpd.pdb", "-f", "/etc/pure-ftpd/pureftpd.passwd"); err != nil {
		return err
	}
	return systemctl(ctx, "restart", "pure-ftpd.service")
}

// E-mail

const vmail = "/var/vmail"

func (e *Engine) afterMail(ctx context.Context, log func(string)) error {
	if _, err := user.Lookup("vmail"); err != nil {
		if err := run(ctx, "useradd", "--system", "--home-dir", vmail, "--shell", "/usr/sbin/nologin", "vmail"); err != nil {
			return err
		}
	}
	if err := run(ctx, "install", "-d", "-o", "vmail", "-g", "vmail", "-m", "0750", vmail); err != nil {
		return err
	}
	if err := run(ctx, "install", "-d", "-o", "_rspamd", "-g", "_rspamd", "-m", "0750", dkimDir); err != nil {
		return err
	}
	cert, key := certDir(0)+"/full.pem", certDir(0)+"/key.pem"
	for path, text := range map[string]string{
		"/etc/rspamd/local.d/dkim_signing.conf":     "path = \"" + dkimDir + "/$domain.key\";\nselector = \"panel\";\nallow_username_mismatch = true;\nuse_domain = \"header\";\nallow_hdrfrom_mismatch_sign_networks = true;\n",
		"/etc/rspamd/local.d/milter_headers.conf":   "use = [\"x-spamd-bar\", \"authentication-results\", \"spam-header\"];\n",
		"/etc/rspamd/local.d/redis.conf":            "servers = \"127.0.0.1\";\n",
		"/etc/rspamd/local.d/worker-proxy.inc":      "bind_socket = \"127.0.0.1:11332\";\nmilter = yes;\ntimeout = 120s;\nupstream \"local\" { default = yes; self_scan = yes; }\n",
		"/etc/rspamd/local.d/worker-normal.inc":     "enabled = false;\n",
		"/etc/rspamd/local.d/worker-controller.inc": "bind_socket = \"127.0.0.1:11334\";\n",
		"/etc/dovecot/sieve/spam.sieve":             "require [\"fileinto\", \"mailbox\"];\nif header :contains \"X-Spam\" \"yes\" { fileinto :create \"Junk\"; stop; }\n",
	} {
		if _, err := write(path, text, 0o644); err != nil {
			return err
		}
	}
	version, _ := output(ctx, "dovecot", "--version")
	conf := dovecot23
	if newer(strings.Split(version+" ", " ")[0], "2.4") >= 0 {
		conf = dovecot24
	}
	if _, err := write("/etc/dovecot/dovecot.conf", strings.NewReplacer("{cert}", cert, "{key}", key).Replace(conf), 0o644); err != nil {
		return err
	}
	if err := run(ctx, "sievec", "/etc/dovecot/sieve/spam.sieve"); err != nil {
		return err
	}
	set := []string{
		"mydestination = localhost", "inet_interfaces = all", "smtpd_banner = $myhostname ESMTP", "disable_vrfy_command = yes", "smtpd_helo_required = yes", "biff = no", "message_size_limit = 52428800", "mailbox_size_limit = 0",
		"virtual_mailbox_domains = texthash:" + postfixDir + "/domains", "virtual_mailbox_maps = texthash:" + postfixDir + "/boxes", "virtual_alias_maps = texthash:" + postfixDir + "/aliases",
		"virtual_transport = lmtp:unix:private/dovecot-lmtp", "smtpd_sasl_type = dovecot", "smtpd_sasl_path = private/auth",
		"smtpd_tls_cert_file = " + cert, "smtpd_tls_key_file = " + key, "smtpd_tls_security_level = may", "smtp_tls_security_level = may", "smtpd_tls_auth_only = yes",
		"smtpd_tls_mandatory_protocols = >=TLSv1.2", "smtp_tls_CApath = /etc/ssl/certs",
		"smtpd_recipient_restrictions = permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination, reject_unknown_recipient_domain",
		"smtpd_relay_restrictions = permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination",
		"smtpd_sender_login_maps = texthash:" + postfixDir + "/senders", "smtpd_milters = inet:127.0.0.1:11332", "non_smtpd_milters = $smtpd_milters", "milter_default_action = accept",
		"mynetworks = 127.0.0.0/8 [::1]/128", "maximal_queue_lifetime = 2d", "smtpd_client_connection_rate_limit = 60", "anvil_rate_time_unit = 60s",
	}
	if err := run(ctx, "postconf", append([]string{"-e"}, set...)...); err != nil {
		return err
	}
	if err := run(ctx, "postconf", "-M", "submission/inet=submission inet n - y - - smtpd", "submissions/inet=submissions inet n - y - - smtpd"); err != nil {
		return err
	}
	for _, p := range []string{"submission", "submissions"} {
		tls := "smtpd_tls_security_level=encrypt"
		if p == "submissions" {
			tls = "smtpd_tls_wrappermode=yes"
		}
		if err := run(ctx, "postconf", "-P", p+"/inet/syslog_name=postfix/"+p, p+"/inet/"+tls, p+"/inet/smtpd_sasl_auth_enable=yes", p+"/inet/smtpd_client_restrictions=permit_sasl_authenticated,reject", p+"/inet/smtpd_sender_restrictions=reject_sender_login_mismatch"); err != nil {
			return err
		}
	}
	// Postfix makes the folder in which Dovecot opens its sockets, so it comes first.
	if err := systemctl(ctx, "enable", "--now", "redis-server.service", "rspamd.service", "postfix.service"); err != nil {
		return err
	}
	if err := applyMail(ctx, core.MailState{}); err != nil {
		return err
	}
	return systemctl(ctx, "enable", "--now", "dovecot.service")
}

const (
	postfixDir = "/etc/postfix/panel"
	dkimDir    = "/var/lib/rspamd/dkim"
)

func applyMail(ctx context.Context, m core.MailState) error {
	if !exists("/usr/bin/rspamd") || !exists("/usr/sbin/postconf") {
		return core.Conflict(core.T("E-mail is not installed on this server.", "Bu sunucuda e-posta kurulu değil."))
	}
	if m.Hostname == "" {
		m.Hostname, _ = os.Hostname()
	}
	host, err := core.Domain("hostname", m.Hostname)
	if err != nil {
		host = "localhost.localdomain"
	}
	var domains, boxes, aliases, senders, users strings.Builder
	names := []string{}
	keys := map[string]string{}
	for _, d := range m.Domains {
		name, err := core.Domain("domain", d.Name)
		if err != nil {
			return err
		}
		names = append(names, name)
		domains.WriteString(name + " ok\n")
		if keys[name], err = dkim(ctx, name); err != nil {
			return err
		}
	}
	belongs := func(a string) (string, error) {
		a, err := core.Email("address", a)
		if err == nil && !slices.Contains(names, a[strings.LastIndex(a, "@")+1:]) {
			err = core.ErrNotFound
		}
		return a, err
	}
	replies := map[string]core.Mailbox{}
	for _, b := range m.Boxes {
		a, err := belongs(b.Address)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(b.Hash, "$6$") || strings.ContainsAny(b.Hash, ":\n") {
			return core.Bad("password", core.T("This password cannot be used.", "Bu parola kullanılamaz."))
		}
		boxes.WriteString(a + " ok\n")
		// Without this line an address for everything would also take the mail of the real mailboxes.
		aliases.WriteString(a + " " + a + "\n")
		senders.WriteString(a + " " + a + "\n")
		if !b.Off {
			local, domain, _ := strings.Cut(a, "@")
			fmt.Fprintf(&users, "%s:%s:vmail:vmail::%s/%s/%s::userdb_quota_rule=*:storage=%dM userdb_quota_storage_size=%dM\n", a, b.Hash, vmail, domain, local, max(b.Quota, 1), max(b.Quota, 1))
		}
		replies[a] = b
	}
	for _, al := range m.Aliases {
		from := al.From
		if rest, all := strings.CutPrefix(from, "@"); all {
			if !slices.Contains(names, rest) {
				return core.ErrNotFound
			}
		} else if from, err = belongs(from); err != nil {
			return err
		}
		var to []string
		for _, t := range al.To {
			if t, err = core.Email("to", t); err != nil {
				return err
			}
			to = append(to, t)
		}
		if len(to) == 0 {
			continue
		}
		aliases.WriteString(from + " " + strings.Join(to, ", ") + "\n")
		if !strings.HasPrefix(from, "@") {
			senders.WriteString(from + " " + strings.Join(to, ", ") + "\n")
		}
	}
	for name, text := range map[string]string{"domains": domains.String(), "boxes": boxes.String(), "aliases": aliases.String(), "senders": senders.String()} {
		if _, err := write(postfixDir+"/"+name, text, 0o644); err != nil {
			return err
		}
	}
	before, _ := os.ReadFile(mailUsers)
	if _, err := write(mailUsers, users.String(), 0o640); err != nil {
		return err
	}
	if g, err := user.LookupGroup("dovecot"); err == nil {
		gid, _ := strconv.Atoi(g.Gid)
		if err := os.Chown(mailUsers, 0, gid); err != nil {
			return err
		}
	}
	for a, b := range replies {
		also := []string{a}
		for _, al := range m.Aliases {
			if slices.Contains(al.To, a) && !strings.HasPrefix(al.From, "@") {
				also = append(also, al.From)
			}
		}
		if err := autoReply(ctx, a, also, b); err != nil {
			return err
		}
	}
	if err := run(ctx, "postconf", "-e", "myhostname = "+host); err != nil {
		return err
	}
	if err := save("mail", "dkim", keys); err != nil {
		return err
	}
	if err := errors.Join(systemctl(ctx, "reload-or-restart", "dovecot.service"), systemctl(ctx, "reload-or-restart", "postfix.service")); err != nil {
		return err
	}
	// Whoever is signed in stays so until they leave. A mailbox that is gone, off or has a new password must not wait for that.
	for _, a := range signedOut(string(before), users.String()) {
		_ = run(ctx, "doveadm", "kick", a) // nobody signed in is an error for it
	}
	return nil
}

const mailUsers = "/etc/dovecot/panel-users"

// signedOut returns the addresses whose password changed or that are no longer in the list.
func signedOut(before, after string) (out []string) {
	hash := func(s string) map[string]string {
		m := map[string]string{}
		for l := range strings.Lines(s) {
			if f := strings.SplitN(l, ":", 3); len(f) == 3 {
				m[f[0]] = f[1]
			}
		}
		return m
	}
	now := hash(after)
	for a, h := range hash(before) {
		if now[a] != h {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

// clearMail deletes the mail of addresses and whole domains that are no longer here. The next owner of a name must not
// find the letters of the last one. What still receives mail is refused, so a wrong call cannot take anything.
func clearMail(ctx context.Context, boxes, domains []string) error {
	if !exists(vmail) {
		return nil
	}
	here := map[string]bool{}
	for _, f := range []string{"domains", "boxes"} {
		b, err := os.ReadFile(postfixDir + "/" + f)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for l := range strings.Lines(string(b)) {
			name, _, _ := strings.Cut(l, " ")
			here[name] = true
		}
	}
	used := core.Conflict(core.T("This address still receives mail.", "Bu adrese hâlâ posta geliyor."))
	root, err := os.OpenRoot(vmail)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, a := range boxes {
		a, err := core.Email("address", a)
		if err != nil {
			return err
		}
		if here[a] {
			return used
		}
		local, domain, _ := strings.Cut(a, "@")
		if core.MailLocal(local) != nil {
			return core.ErrNotFound
		}
		if err := root.RemoveAll(domain + "/" + local); err != nil {
			return err
		}
	}
	for _, d := range domains {
		d, err := core.Domain("domain", d)
		if err != nil {
			return err
		}
		if here[d] {
			return used
		}
		if err := errors.Join(root.RemoveAll(d), drop(dkimDir+"/"+d+".key", dkimDir+"/"+d+".txt")); err != nil {
			return err
		}
	}
	return nil
}

// autoReply writes the answer of somebody who is away. Mail that is itself automatic gets none.
func autoReply(ctx context.Context, address string, also []string, b core.Mailbox) error {
	local, domain, _ := strings.Cut(address, "@")
	path := filepath.Join(vmail, domain, local, "autoreply.sieve")
	if b.Reply == "" {
		return drop(path, strings.TrimSuffix(path, ".sieve")+".svbin")
	}
	text := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	subject, err := core.Line("subject", b.Subject, 200)
	if err != nil {
		return err
	}
	if subject == "" {
		subject = "Re"
	}
	if len(b.Reply) > 8000 || strings.Contains(b.Reply, "\x00") {
		return core.Bad("reply", core.T("This text is too long.", "Bu metin çok uzun."))
	}
	if err := run(ctx, "install", "-d", "-o", "vmail", "-g", "vmail", "-m", "0750", vmail+"/"+domain, vmail+"/"+domain+"/"+local); err != nil {
		return err
	}
	if _, err := write(path, "require [\"vacation\"];\nvacation :days 1 :addresses [\""+strings.Join(also, "\", \"")+"\"] :subject \""+text.Replace(subject)+"\" \""+text.Replace(b.Reply)+"\";\n", 0o644); err != nil {
		return err
	}
	return run(ctx, "chown", "vmail:vmail", path)
}

// dkim returns the text of the DNS record that belongs to the signing key of a domain, and makes the key first.
func dkim(ctx context.Context, domain string) (string, error) {
	key, txt := dkimDir+"/"+domain+".key", dkimDir+"/"+domain+".txt"
	if !exists(key) {
		s, err := output(ctx, "rspamadm", "dkim_keygen", "-s", "panel", "-b", "2048", "-d", domain, "-k", key)
		if err != nil {
			return "", err
		}
		var v strings.Builder
		for _, m := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(s, -1) {
			v.WriteString(m[1])
		}
		if _, err := write(txt, v.String(), 0o644); err != nil {
			return "", err
		}
		if err := run(ctx, "chown", "_rspamd:_rspamd", key); err != nil {
			return "", err
		}
	}
	b, err := os.ReadFile(txt)
	return string(b), err
}

const mailFolders = `
namespace inbox {
  inbox = yes
  separator = /
  mailbox Drafts {
    special_use = \Drafts
    auto = subscribe
  }
  mailbox Sent {
    special_use = \Sent
    auto = subscribe
  }
  mailbox Junk {
    special_use = \Junk
    auto = subscribe
  }
  mailbox Trash {
    special_use = \Trash
    auto = subscribe
  }
}
service lmtp {
  unix_listener /var/spool/postfix/private/dovecot-lmtp {
    mode = 0600
    user = postfix
    group = postfix
  }
}
service auth {
  unix_listener /var/spool/postfix/private/auth {
    mode = 0660
    user = postfix
    group = postfix
  }
}
`

const dovecot23 = `# Written by the panel. Changes in this file are lost.
protocols = imap pop3 lmtp sieve
listen = *, ::
ssl = required
ssl_cert = <{cert}
ssl_key = <{key}
ssl_min_protocol = TLSv1.2
disable_plaintext_auth = yes
auth_mechanisms = plain login
mail_location = maildir:~/Maildir
mail_plugins = quota
first_valid_uid = 100
passdb {
  driver = passwd-file
  args = scheme=SHA512-CRYPT username_format=%u /etc/dovecot/panel-users
}
userdb {
  driver = passwd-file
  args = username_format=%u /etc/dovecot/panel-users
}
plugin {
  quota = maildir:User quota
  sieve = file:~/sieve;active=~/.dovecot.sieve
  sieve_before = /etc/dovecot/sieve/spam.sieve
  sieve_before2 = file:~/autoreply.sieve
}
protocol lmtp {
  mail_plugins = quota sieve
}
protocol imap {
  mail_plugins = quota imap_quota
}
` + mailFolders

const dovecot24 = `# Written by the panel. Changes in this file are lost.
dovecot_config_version = 2.4.0
dovecot_storage_version = 2.4.0
protocols = imap pop3 lmtp sieve
listen = *, ::
ssl = required
ssl_server_cert_file = {cert}
ssl_server_key_file = {key}
ssl_min_protocol = TLSv1.2
auth_allow_cleartext = no
auth_mechanisms = plain login
mail_driver = maildir
mail_path = ~/Maildir
first_valid_uid = 100
mail_plugins {
  quota = yes
}
passdb passwd-file {
  passwd_file_path = /etc/dovecot/panel-users
  default_password_scheme = SHA512-CRYPT
}
userdb passwd-file {
  passwd_file_path = /etc/dovecot/panel-users
}
quota "User quota" {
  driver = maildir
}
sieve_script personal {
  driver = file
  path = ~/sieve
  active_path = ~/.dovecot.sieve
}
sieve_script spam {
  type = before
  driver = file
  path = /etc/dovecot/sieve/spam.sieve
}
sieve_script autoreply {
  type = before
  driver = file
  path = ~/autoreply.sieve
}
protocol lmtp {
  mail_plugins {
    sieve = yes
  }
}
protocol imap {
  mail_plugins {
    imap_quota = yes
  }
}
` + mailFolders
