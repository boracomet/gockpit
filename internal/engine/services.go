package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

func (e *Engine) services() {
	e.cronOps()
	e.vault()
	e.moves()
	e.imports()
	e.apps()
	e.firewall()
	e.updates()
	e.mail()
	e.dns()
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
	if err := systemctl(ctx, "restart", "pure-ftpd.service"); err != nil {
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
	// The server looks into this file at every sign-in. A restart for each change would be one too many soon: after a few of
	// them systemd starts it no more.
	return run(ctx, "pure-pw", "mkdb", "/etc/pure-ftpd/pureftpd.pdb", "-f", "/etc/pure-ftpd/pureftpd.passwd")
}
