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
	e.mail()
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

func (e *Engine) afterWAF(ctx context.Context, log func(string)) error {
	_, err := write(brand.Etc+"/modsecurity.conf", `SecRuleEngine On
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
Include /etc/modsecurity/crs/REQUEST-900-EXCLUSION-RULES-BEFORE-CRS.conf
Include /usr/share/modsecurity-crs/rules/*.conf
Include /etc/modsecurity/crs/RESPONSE-999-EXCLUSION-RULES-AFTER-CRS.conf
`, 0o644)
	if err != nil {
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
	if err := os.MkdirAll(dir, 0o750); err != nil {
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
	if err := st.putFor("/etc/bind/panel.conf", conf.String(), 0o640, groupOf("bind")); err != nil {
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
		if err := errors.Join(os.Chown(dir, uid, gid), os.Chmod(dir, 0o750)); err != nil {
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
