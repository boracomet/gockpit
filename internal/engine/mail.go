package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/foreign"
)

// E-mail: Postfix sends and receives, Dovecot keeps the mailboxes, Rspamd looks for spam.

const (
	vmail      = "/var/vmail"
	postfixDir = "/etc/postfix/panel"
	dkimDir    = "/var/lib/rspamd/dkim"
	mailUsers  = "/etc/dovecot/panel-users"
	mailCerts  = "/etc/dovecot/panel-names.conf"
)

func hasMail() bool {
	return exists("/usr/bin/rspamd") && exists("/usr/sbin/postconf") && exists("/usr/sbin/dovecot")
}

func mailState() (core.MailState, error) { return load[core.MailState]("mail", "state") }

func (e *Engine) mail() {
	e.queue()
	e.doorOps()
	e.webmailOps()
	e.limitOps()
	e.traceOps()
	listOps(e)
	e.waysOps()
	e.fetchOps()
	add(e, "mail.apply", func(ctx context.Context, in core.MailState, _ func(string)) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return nil, e.applyMail(ctx, in)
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
}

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
	if _, err := mailBase(ctx, true); err != nil {
		return err
	}
	// Postfix makes the folder in which Dovecot opens its sockets, so it comes first.
	if err := systemctl(ctx, "enable", "--now", "redis-server.service", "rspamd.service", "postfix.service"); err != nil {
		return err
	}
	st, err := mailState()
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	e.mu.Lock()
	e.staleMail("rspamd", "dovecot", "postfix")
	err = e.applyMail(ctx, st)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if err := systemctl(ctx, "enable", "--now", "dovecot.service"); err != nil {
		return err
	}
	// Mail works without it, so a download that fails is no reason to stop here.
	if err := e.openDoor(ctx, log); err != nil {
		slog.Error("webmail not installed", "err", err)
		log(core.T("Mail works, but the pages for mail in the browser could not be installed. Try again under Programs.", "E-posta çalışıyor ama tarayıcıdaki posta sayfaları kurulamadı. Programlar sayfasından yeniden deneyin.").EN)
	}
	return nil
}

// refreshMail brings the settings of the mail programs up to date after an update of the engine.
func (e *Engine) refreshMail(ctx context.Context) {
	if !hasMail() {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	changed, err := mailBase(ctx, false)
	if err != nil {
		slog.Error("mail settings not refreshed", "err", err)
		return
	}
	if changed {
		e.staleMail("rspamd", "dovecot", "postfix")
		// Without a saved state the panel sends everything soon.
		if st, err := mailState(); err == nil {
			if err := e.applyMail(ctx, st); err != nil {
				slog.Error("mail settings not refreshed", "err", err)
			}
		}
	}
	if hasDoor() || doorVersion() != "" {
		if err := e.startDoor(ctx); err != nil {
			slog.Error("webmail not refreshed", "err", err)
		}
	}
}

// mailFiles are the settings that are the same on every server.
func mailFiles(dovecot string) map[string]string {
	cert, key := certDir(0)+"/full.pem", certDir(0)+"/key.pem"
	conf := dovecot23
	if newer(dovecot, "2.4") >= 0 {
		conf = dovecot24
	}
	files := map[string]string{
		"/etc/rspamd/local.d/dkim_signing.conf":     "path = \"" + dkimDir + "/$domain.key\";\nselector = \"panel\";\nallow_username_mismatch = true;\nuse_domain = \"header\";\nallow_hdrfrom_mismatch_sign_networks = false;\nallow_envfrom_empty = false;\n",
		"/etc/rspamd/local.d/redis.conf":            "servers = \"127.0.0.1\";\n",
		"/etc/rspamd/local.d/worker-proxy.inc":      "bind_socket = \"127.0.0.1:11332\";\nmilter = yes;\ntimeout = 120s;\nupstream \"local\" { default = yes; self_scan = yes; }\n",
		"/etc/rspamd/local.d/worker-normal.inc":     "enabled = false;\n",
		"/etc/rspamd/local.d/worker-controller.inc": "bind_socket = \"127.0.0.1:11334\";\n",
		"/etc/dovecot/dovecot.conf":                 strings.NewReplacer("{cert}", cert, "{key}", key).Replace(conf),
	}
	maps.Copy(files, spamFiles())
	return files
}

// sendmailFile is the program sendmail for the sites and customers of this server: the one of Postfix is not for them, for
// it goes past the limits. A sendmail that somebody put there by hand stays.
const sendmailFile = "/usr/local/bin/sendmail"

func putSendmail() error {
	const mark = "# passes a letter to the mail server of this machine"
	if old, err := os.ReadFile(sendmailFile); err == nil && !strings.Contains(string(old), mark) {
		return nil
	}
	_, err := write(sendmailFile, "#!/bin/sh\n"+mark+"\nexec /usr/local/bin/"+brand.Bin+" sendmail \"$@\"\n", 0o755)
	return err
}

func postfixSettings() []string {
	cert, key := certDir(0)+"/full.pem", certDir(0)+"/key.pem"
	return append([]string{
		"mydestination = localhost", "inet_interfaces = all", "smtpd_banner = $myhostname ESMTP", "disable_vrfy_command = yes", "smtpd_helo_required = yes", "biff = no", "message_size_limit = 52428800", "mailbox_size_limit = 0",
		"virtual_mailbox_domains = texthash:" + postfixDir + "/domains", "virtual_mailbox_maps = texthash:" + postfixDir + "/boxes", "virtual_alias_maps = texthash:" + postfixDir + "/aliases",
		"virtual_transport = lmtp:unix:private/dovecot-lmtp", "smtpd_sasl_type = dovecot", "smtpd_sasl_path = private/auth",
		"smtpd_tls_cert_file = " + cert, "smtpd_tls_key_file = " + key, "smtpd_tls_security_level = may", "smtp_tls_security_level = may", "smtpd_tls_auth_only = yes",
		"tls_server_sni_maps = texthash:" + postfixDir + "/names",
		"smtpd_tls_mandatory_protocols = >=TLSv1.2", "smtp_tls_CApath = /etc/ssl/certs",
		"smtpd_recipient_restrictions = permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination, check_recipient_access texthash:" + postfixDir + "/spare_ask, reject_unknown_recipient_domain",
		"smtpd_relay_restrictions = permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination",
		"smtpd_sender_login_maps = texthash:" + postfixDir + "/senders", "smtpd_milters = inet:127.0.0.1:11332", "non_smtpd_milters = $smtpd_milters", "milter_default_action = accept",
		"mynetworks = 127.0.0.0/8 [::1]/128", "smtpd_client_connection_rate_limit = 60",
		"smtpd_end_of_data_restrictions = check_policy_service unix:" + limitSocket + ", check_policy_service { unix:" + limitSocket + ", policy_context=" + copyContext + " }", "smtpd_policy_service_default_action = DUNNO", "authorized_submit_users = root, vmail", "authorized_mailq_users = root", "authorized_flush_users = root", "anvil_rate_time_unit = 60s",
	}, append(waysSettings(), listsSettings()...)...)
}

// mailBase writes these settings and reports whether they differ from the last time.
func mailBase(ctx context.Context, always bool) (bool, error) {
	version, _ := output(ctx, "dovecot", "--version")
	files, set := mailFiles(strings.Split(version+" ", " ")[0]), postfixSettings()
	h := sha256.New()
	for _, k := range sortedKeys(files) {
		fmt.Fprintf(h, "%s\n%s\n", k, files[k])
	}
	fmt.Fprintf(h, "%q", set)
	sum := hex.EncodeToString(h.Sum(nil))
	if old, err := load[string]("mail", "base"); !always && err == nil && old == sum {
		return false, nil
	}
	for path, text := range files {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(text, "#!") {
			mode = 0o755
		}
		if _, err := write(path, text, mode); err != nil {
			return false, err
		}
	}
	needed := []string{postfixDir + "/names", postfixDir + "/lists", postfixDir + "/headers", mailCerts, ticketFile}
	for _, n := range waysMaps {
		needed = append(needed, postfixDir+"/"+n)
	}
	for _, f := range needed {
		if !exists(f) {
			group := "dovecot"
			if strings.HasPrefix(f, postfixDir) {
				group = "postfix"
			}
			if _, err := writeFor(f, "", 0o640, groupOf(group)); err != nil {
				return false, err
			}
		}
	}
	for _, f := range []string{"spam", "ham"} {
		if err := run(ctx, "sievec", "-P", "sieve_imapsieve", "-P", "sieve_extprograms", "-x", "+vnd.dovecot.pipe +vnd.dovecot.environment", sieveCommon+"/learn-"+f+".sieve"); err != nil {
			return false, err
		}
	}
	if err := run(ctx, "postconf", append([]string{"-e"}, set...)...); err != nil {
		return false, err
	}
	if err := run(ctx, "postconf", "-M", "submission/inet=submission inet n - y - - smtpd", "submissions/inet=submissions inet n - y - - smtpd"); err != nil {
		return false, err
	}
	for _, p := range []string{"submission", "submissions"} {
		tls := "smtpd_tls_security_level=encrypt"
		if p == "submissions" {
			tls = "smtpd_tls_wrappermode=yes"
		}
		if err := run(ctx, "postconf", "-P", p+"/inet/syslog_name=postfix/"+p, p+"/inet/"+tls, p+"/inet/smtpd_sasl_auth_enable=yes", p+"/inet/smtpd_client_restrictions=permit_sasl_authenticated,reject", p+"/inet/smtpd_sender_restrictions=reject_sender_login_mismatch"); err != nil {
			return false, err
		}
	}
	if err := errors.Join(putSendmail(), waysServices(ctx), listsBase(ctx)); err != nil {
		return false, err
	}
	return true, save("mail", "base", sum)
}

// staleMail notes that these programs have to read their settings again, freshMail lets them do it. Postfix takes a second or
// two for that, so it is only asked when it has to.
func (e *Engine) staleMail(names ...string) {
	for _, n := range names {
		e.stale[n] = true
	}
}

func (e *Engine) freshMail(ctx context.Context) error {
	for _, n := range []string{"rspamd", "dovecot", "postfix"} {
		if !e.stale[n] {
			continue
		}
		if err := systemctl(ctx, "reload-or-restart", n+".service"); err != nil {
			return err
		}
		delete(e.stale, n)
	}
	return nil
}

func (e *Engine) applyMail(ctx context.Context, m core.MailState) error {
	if !hasMail() {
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
	away := map[string]bool{} // domains whose mailboxes are somewhere else
	for _, d := range m.Domains {
		name, err := core.Domain("domain", d.Name)
		if err != nil {
			return err
		}
		if err := doorAway(d); err != nil {
			return err
		}
		names = append(names, name)
		if d.Ways.Where == core.MailHere {
			domains.WriteString(name + " ok\n")
		} else {
			away[name] = true
		}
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
	for _, b := range m.Boxes {
		a, err := belongs(b.Address)
		if err != nil {
			return err
		}
		if foreign.MailHash(b.Hash) != b.Hash || b.Hash == "" {
			return core.Bad("password", core.T("This password cannot be used.", "Bu parola kullanılamaz."))
		}
		if !away[a[strings.LastIndex(a, "@")+1:]] {
			boxes.WriteString(a + " ok\n")
			// Without this line an address for everything would also take the mail of the real mailboxes.
			aliases.WriteString(a + " " + a + "\n")
		}
		senders.WriteString(a + " " + a + "\n")
		if !b.Off {
			local, domain, _ := strings.Cut(a, "@")
			fmt.Fprintf(&users, "%s:%s:vmail:vmail::%s/%s/%s::userdb_quota_rule=*:storage=%dM userdb_quota_storage_size=%dM\n", a, b.Hash, vmail, domain, local, max(b.Quota, 1), max(b.Quota, 1))
		}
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
		if !away[from[strings.LastIndex(from, "@")+1:]] {
			aliases.WriteString(from + " " + strings.Join(to, ", ") + "\n")
		}
		if !strings.HasPrefix(from, "@") {
			senders.WriteString(from + " " + strings.Join(to, ", ") + "\n")
		}
	}
	listBoxes, listAliases, listWays, lists, err := listLines(m, func(d string) bool { return !away[d] })
	if err != nil {
		return err
	}
	boxes.WriteString(listBoxes)
	aliases.WriteString(listAliases)
	if err := putLists(host, lists); err != nil {
		return err
	}
	for name, text := range map[string]string{"domains": domains.String(), "boxes": boxes.String(), "aliases": aliases.String(), "senders": senders.String(), "lists": listWays, "headers": ownNotes(host)} {
		changed, err := writeFor(postfixDir+"/"+name, text, 0o640, groupOf("postfix"))
		if err != nil {
			return err
		}
		if changed {
			e.staleMail("postfix")
		}
	}
	before, _ := os.ReadFile(mailUsers)
	if changed, err := writeFor(mailUsers, users.String(), 0o640, groupOf("dovecot")); err != nil {
		return err
	} else if changed {
		e.staleMail("dovecot") // it would miss a second change within the same second
	}
	if err := errors.Join(e.applyWays(ctx, m), sieves(ctx, m), e.applySpam(ctx, m)); err != nil {
		return err
	}
	if now, err := output(ctx, "postconf", "-h", "myhostname"); err != nil || strings.TrimSpace(now) != host {
		if err := run(ctx, "postconf", "-e", "myhostname = "+host); err != nil {
			return err
		}
		e.staleMail("postfix")
	}
	if err := errors.Join(save("mail", "dkim", keys), save("mail", "state", m)); err != nil {
		return err
	}
	if changed, err := mailNames(m); err != nil {
		return err
	} else if changed {
		e.staleMail("dovecot", "postfix")
	}
	e.count.learn(m)
	if err := e.moveDoors(ctx); err != nil {
		return err
	}
	if err := e.freshMail(ctx); err != nil {
		return err
	}
	// Whoever is signed in stays so until they leave. A mailbox that is gone, off or has a new password must not wait for that.
	gone := signedOut(string(before), users.String())
	if err := dropTickets(m, gone); err != nil {
		return err
	}
	// Most of the time a stolen password is why a mailbox is held, so a new one ends it.
	var free []string
	for _, a := range gone {
		free = append(free, "box:"+a)
	}
	if err := e.release(free...); err != nil {
		return err
	}
	for _, a := range gone {
		_ = run(ctx, "doveadm", "kick", a) // nobody signed in is an error for it
	}
	return nil
}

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
	if m, err := mailState(); err == nil { // with the mailboxes elsewhere Postfix knows nothing of them
		for _, d := range m.Domains {
			here[d.Name] = true
		}
		for _, b := range m.Boxes {
			here[b.Address] = true
		}
		for _, a := range boxes {
			here[a] = here[a] || isList(m, a)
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
		forgetCube(ctx, a)
		if err := errors.Join(forgetDav(domain, local), forgetList(domain, local)); err != nil {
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
		forgetCubes(ctx, d)
		if err := errors.Join(root.RemoveAll(d), forgetDav(d, ""), forgetList(d, ""), drop(dkimDir+"/"+d+".key", dkimDir+"/"+d+".txt")); err != nil {
			return err
		}
	}
	return nil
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
  # Open to everybody by default: any website could put letters into any mailbox, past the filter and the limits.
  unix_listener lmtp {
    mode = 0600
  }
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
passdb {
  driver = passwd-file
  args = username_format=%u /etc/dovecot/panel-tickets
}
userdb {
  driver = passwd-file
  args = username_format=%u /etc/dovecot/panel-users
}
plugin {
  quota = maildir:User quota
  sieve = file:~/sieve;active=~/.dovecot.sieve
  sieve_before = file:/etc/dovecot/panel/%d/%n.sieve
  sieve_max_redirects = 20
  sieve_redirect_envelope_from = recipient
  sieve_vacation_send_from_recipient = yes
  sieve_plugins = sieve_imapsieve sieve_extprograms
  sieve_pipe_bin_dir = /etc/dovecot/sieve/bin
  sieve_global_extensions = +vnd.dovecot.pipe +vnd.dovecot.environment
  imapsieve_mailbox1_name = Junk
  imapsieve_mailbox1_causes = COPY
  imapsieve_mailbox1_before = file:/etc/dovecot/sieve/learn-spam.sieve
  imapsieve_mailbox2_name = *
  imapsieve_mailbox2_from = Junk
  imapsieve_mailbox2_causes = COPY
  imapsieve_mailbox2_before = file:/etc/dovecot/sieve/learn-ham.sieve
}
protocol lmtp {
  mail_plugins = quota sieve
}
protocol imap {
  mail_plugins = quota imap_quota imap_sieve
}
!include_try ` + mailCerts + "\n" + mailFolders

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
passdb tickets {
  driver = passwd-file
  passwd_file_path = /etc/dovecot/panel-tickets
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
sieve_script rules {
  type = before
  driver = file
  path = /etc/dovecot/panel/%{user | domain}/%{user | username}.sieve
}
sieve_max_redirects = 20
sieve_redirect_envelope_from = recipient
sieve_vacation_send_from_recipient = yes
sieve_plugins {
  sieve_imapsieve = yes
  sieve_extprograms = yes
}
sieve_pipe_bin_dir = /etc/dovecot/sieve/bin
sieve_global_extensions {
  vnd.dovecot.pipe = yes
  vnd.dovecot.environment = yes
}
mailbox Junk {
  sieve_script learn-spam {
    type = before
    cause = copy
    driver = file
    path = /etc/dovecot/sieve/learn-spam.sieve
  }
}
imapsieve_from Junk {
  sieve_script learn-ham {
    type = before
    cause = copy
    driver = file
    path = /etc/dovecot/sieve/learn-ham.sieve
  }
}
protocol lmtp {
  mail_plugins {
    sieve = yes
  }
}
protocol imap {
  mail_plugins {
    imap_quota = yes
    imap_sieve = yes
  }
}
!include_try ` + mailCerts + "\n" + mailFolders
