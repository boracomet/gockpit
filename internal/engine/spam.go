package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// Rspamd gives every letter points. What the points mean is up to the mailbox, see sieve.go. It learns from what people
// move into and out of the spam folder, for each mail domain on its own, so nobody spoils the filter of others.

const (
	rspamdDir   = "/etc/rspamd/local.d"
	sieveCommon = "/etc/dovecot/sieve"
	learnFrom   = 10 // so many letters of each kind have to be learned before it counts
)

func spamFiles() map[string]string {
	learn := func(kind, unless string) string {
		return `require ["vnd.dovecot.pipe", "copy", "imapsieve", "environment", "variables"];
` + unless + `if environment :matches "imap.user" "*" { set "user" "${1}"; }
pipe :copy "learn" ["` + kind + `", "${user}"];
`
	}
	return map[string]string{
		rspamdDir + "/milter_headers.conf": "use = [\"x-spamd-bar\", \"authentication-results\", \"spam-header\", \"x-spam-level\"];\n" +
			// Mailing lists want to know that somebody was signed in. With which name is nobody's business. Webmail comes from this
			// machine, so the second line is needed too.
			"authenticated_headers = [\"authentication-results\"];\nlocal_headers = [\"authentication-results\"];\nroutines {\n  authentication-results {\n    add_smtp_user = false;\n  }\n}\n",
		rspamdDir + "/classifier-bayes.conf": fmt.Sprintf(`min_learns = %d;
expire = 8640000;
per_user = <<EOD
return function(task)
  if task:get_user() then return nil end
  local to = task:get_recipients('smtp') or task:get_recipients('mime')
  if to and to[1] and to[1].domain then return to[1].domain:lower() end
  return nil
end
EOD;
`, learnFrom),
		sieveCommon + "/learn-spam.sieve": learn("spam", ""),
		sieveCommon + "/learn-ham.sieve":  learn("ham", "if environment :is \"imap.mailbox\" \"Trash\" { stop; }\n"),
		sieveCommon + "/bin/learn": `#!/bin/sh
# learn spam|ham ADDRESS: a letter on the input teaches the spam filter. Moving mail works even when this does not.
case "$1" in spam|ham) timeout 20 rspamc -h 127.0.0.1:11334 -r "$2" "learn_$1" >/dev/null 2>&1 ;; esac
exit 0
`,
	}
}

// spamSettings are the files of Rspamd that the panel can change.
func spamSettings(m core.MailState) map[string]string {
	off := func(b bool) string {
		if b {
			return "enabled = false;\n"
		}
		return ""
	}
	type rule struct {
		Priority int            `json:"priority"`
		From     []string       `json:"from,omitempty"`
		Mime     []string       `json:"from_mime,omitempty"`
		To       []string       `json:"rcpt"`
		Apply    map[string]any `json:"apply"`
	}
	var rules strings.Builder
	n := 0
	// Rspamd refuses from 15 points on, before any mailbox has a say, so it has to know who is welcome.
	welcome := func(to string, r core.SpamRules) {
		if len(r.Allow) == 0 {
			return
		}
		apply := map[string]any{"actions": map[string]float64{"reject": 9999, "greylist": 9999}}
		for _, x := range []rule{{Priority: 10, From: r.Allow, To: []string{to}, Apply: apply}, {Priority: 10, Mime: r.Allow, To: []string{to}, Apply: apply}} {
			raw, _ := json.Marshal(x)
			n++
			fmt.Fprintf(&rules, "welcome_%d %s\n", n, raw)
		}
	}
	for _, d := range m.Domains {
		welcome("@"+d.Name, d.Spam)
	}
	for _, b := range m.Boxes {
		welcome(b.Address, b.Rules.Spam)
	}
	return map[string]string{
		rspamdDir + "/greylist.conf": off(m.Filter.NoGrey),
		rspamdDir + "/rbl.conf":      off(m.Filter.NoLists),
		rspamdDir + "/surbl.conf":    off(m.Filter.NoLists),
		rspamdDir + "/settings.conf": "# Written by the panel. Changes in this file are lost.\n" + rules.String(),
	}
}

func (e *Engine) applySpam(ctx context.Context, m core.MailState) error {
	s := &steps{changed: map[string]bool{}}
	changed := false
	for path, text := range spamSettings(m) {
		old, err := os.ReadFile(path)
		if err == nil && string(old) == text || err != nil && text == "" {
			continue
		}
		changed = true
		if err := s.putFor(path, text, 0o640, groupOf("_rspamd")); err != nil {
			s.back()
			return err
		}
	}
	if !changed {
		return nil
	}
	if err := run(ctx, "rspamadm", "configtest", "-q"); err != nil {
		s.back()
		return err
	}
	e.staleMail("rspamd")
	return nil
}

var readFor = "2days" // a letter that stays in the inbox so long is no spam

var reDoc = regexp.MustCompile(`^([0-9a-f]{32}) ([0-9]+)$`)

// teachHam gives the filter ordinary mail to compare with. People only tell it what is spam, and without the other side
// it learns nothing. It takes letters that were read days ago and still lie in the inbox, never more than were spam.
func teachHam(ctx context.Context) {
	m, err := mailState()
	if err != nil || !hasMail() {
		return
	}
	for _, d := range m.Domains {
		count := func(kind string) int {
			s, _ := output(ctx, "redis-cli", "-h", "127.0.0.1", "hget", "RS"+d.Name, "learns_"+kind)
			n, _ := strconv.Atoi(strings.TrimSpace(s))
			return n
		}
		spam := count("spam")
		want := 0
		if spam > 0 {
			want = min(max(spam, learnFrom)+2-count("ham"), 40)
		}
		for _, b := range m.Boxes {
			if want <= 0 {
				break
			}
			if b.Off || !strings.HasSuffix(b.Address, "@"+d.Name) {
				continue
			}
			list, err := output(ctx, "doveadm", "search", "-u", b.Address, "mailbox", "INBOX", "seen", "undeleted", "savedbefore", readFor, "savedsince", "60days", "smaller", "200k")
			if err != nil {
				continue
			}
			lines := slices.Collect(strings.Lines(list))
			slices.Reverse(lines)
			for _, l := range lines {
				at := reDoc.FindStringSubmatch(strings.TrimSpace(l))
				if at == nil || want <= 0 || ctx.Err() != nil {
					break
				}
				text, err := output(ctx, "doveadm", "-f", "pager", "fetch", "-u", b.Address, "text", "mailbox-guid", at[1], "uid", at[2])
				if err != nil {
					continue
				}
				text = strings.TrimPrefix(strings.TrimPrefix(text, "text:"), "\n")
				if err := (cmd{name: "rspamc", args: []string{"-h", "127.0.0.1:11334", "-r", b.Address, "learn_ham"}, in: strings.NewReader(text)}).run(ctx); err == nil {
					want--
				}
			}
		}
	}
}

// keepMail does the daily work around mail, at a quiet hour.
func (e *Engine) keepMail(ctx context.Context) {
	for {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), 4, 20, 0, 0, time.Local)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
			slog.Debug("teaching the spam filter")
			teachHam(ctx)
		}
	}
}
