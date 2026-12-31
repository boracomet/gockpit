package engine

import (
	"fmt"
	"strings"
	"testing"
)

const traceLog = `1798725300.1 h postfix/submission/smtpd[1]: AAAAAA1: client=home.example[192.0.2.4], sasl_method=PLAIN, sasl_username=ada@bir.test
1798725300.2 h postfix/cleanup[2]: AAAAAA1: message-id=<1@bir.test>
1798725300.3 h postfix/qmgr[3]: AAAAAA1: from=<ada@bir.test>, size=407, nrcpt=3 (queue active)
1798725300.4 h postfix/smtp[4]: AAAAAA1: to=<can@iki.test>, relay=mail.iki.test[192.0.2.5]:25, delay=0.25, delays=0.06/0.01/0.04/0.14, dsn=2.0.0, status=sent (250 2.0.0 Ok: queued as 803DB21CE19)
1798725300.4 h postfix/smtp[4]: AAAAAA1: to=<ece@iki.test>, relay=mail.iki.test[192.0.2.5]:25, delay=4.6, delays=0.06/0.01/0.05/4.5, dsn=4.7.1, status=deferred (host mail.iki.test[192.0.2.5] said: 451 4.7.1 Try again later (in reply to end of DATA command))
1798725300.5 h postfix/lmtp[4]: AAAAAA1: to=<ada@bir.test>, orig_to=<hepsi@bir.test>, relay=panel[private/dovecot-lmtp], delay=0.07, dsn=2.0.0, status=sent (250 2.0.0 <ada@bir.test> J39F Saved)
1798725400.0 h postfix/smtp[4]: AAAAAA1: to=<ece@iki.test>, relay=mail.iki.test[192.0.2.5]:25, delay=99, dsn=2.0.0, status=sent (250 ok)
1798725400.1 h postfix/qmgr[3]: AAAAAA1: removed
1798725401.0 h postfix/smtpd[1]: BBBBBB2: client=localhost[127.0.0.1]
1798725401.1 h postfix/smtpd[1]: BBBBBB2: info: END-OF-MESSAGE from localhost[127.0.0.1]: sent by site:12; from=<shop@uc.test> to=<x@far.test> proto=ESMTP helo=<site-12.panel>
1798725401.2 h postfix/qmgr[3]: BBBBBB2: from=<shop@uc.test>, size=300, nrcpt=1 (queue active)
1798725401.3 h postfix/smtp[4]: BBBBBB2: to=<x@far.test>, relay=none, delay=1, dsn=4.4.1, status=deferred (connect to far.test[192.0.2.9]:25: Connection refused)
1798725500.0 h postfix/postsuper[9]: BBBBBB2: removed
1798725600.0 h postfix/smtpd[1]: AAAAAA1: client=out.example[192.0.2.8]
1798725600.1 h postfix/cleanup[2]: AAAAAA1: milter-reject: END-OF-MESSAGE from out.example[192.0.2.8]: 5.7.1 Spam message rejected; from=<bad@out.example> to=<ada@bir.test> proto=ESMTP helo=<out.example>
1798725700.0 h postfix/smtpd[1]: NOQUEUE: reject: RCPT from out.example[192.0.2.8]: 550 5.1.1 <no@bir.test>: Recipient address rejected: User unknown in virtual mailbox table; from=<bad@out.example> to=<no@bir.test> proto=ESMTP helo=<out.example>
1798725701.0 h postfix/smtpd[1]: NOQUEUE: reject: RCPT from out.example[192.0.2.8]: 450 4.1.8 <a@b.c>: Sender address rejected; from=<bad@out.example> to=<nobody@uc.test> proto=ESMTP helo=<out.example>`

func TestTrails(t *testing.T) {
	all := trails(strings.Split(traceLog, "\n"))
	folders(all, []string{"1798725300.6 h dovecot[7]: lmtp(ada@bir.test)<1><x>: sieve: msgid=<1@bir.test>: fileinto action: stored mail into mailbox 'Muhasebe'"})
	show := func(only ...string) string {
		var b strings.Builder
		for _, x := range visible(all, only, map[string]bool{"bir.test": true, "iki.test": true, "uc.test": true}) {
			fmt.Fprintf(&b, "%s %s via %s:", x.ID, x.From, x.Via)
			for _, f := range x.To {
				fmt.Fprintf(&b, " %s=%s%s", f.Address, f.State, f.Folder)
			}
			b.WriteString("\n")
		}
		return b.String()
	}
	want := ` bad@out.example via : nobody@uc.test=later
 bad@out.example via : no@bir.test=refused
AAAAAA1 bad@out.example via out.example[192.0.2.8]: ada@bir.test=refused
BBBBBB2 shop@uc.test via site:12: x@far.test=deleted
AAAAAA1 ada@bir.test via ada@bir.test: can@iki.test=sent ece@iki.test=sent ada@bir.test=folderMuhasebe
`
	if got := show(); got != want {
		t.Errorf("everything:\n%s", got)
	}
	// Others see only what is theirs: never who else got a letter.
	if got := show("iki.test"); got != "AAAAAA1 ada@bir.test via ada@bir.test: can@iki.test=sent ece@iki.test=sent\n" {
		t.Errorf("iki.test sees:\n%s", got)
	}
	// A stranger who writes our address as the sender does not show us who else has mail here, and nobody learns into which
	// folder somebody else puts a letter.
	forged := trails([]string{"1798725300.1 h postfix/smtpd[1]: CCCCCC3: client=out.example[192.0.2.8]", "1798725300.2 h postfix/qmgr[3]: CCCCCC3: from=<ada@bir.test>, size=4, nrcpt=2 (queue active)",
		"1798725300.3 h postfix/lmtp[4]: CCCCCC3: to=<can@iki.test>, relay=panel[private/dovecot-lmtp], dsn=2.0.0, status=sent (250 Saved)"})
	at := map[string]bool{"bir.test": true, "iki.test": true}
	if got := visible(forged, []string{"bir.test"}, at); len(got) != 0 {
		t.Errorf("a forged sender shows %+v", got)
	}
	forged[0].Via, forged[0].To[0].State, forged[0].To[0].Folder = "ada@bir.test", "folder", "Junk"
	if got := visible(forged, []string{"bir.test"}, at); len(got) != 1 || got[0].To[0].State != "sent" || got[0].To[0].Folder != "" {
		t.Errorf("the folder of somebody else: %+v", got)
	}
	ids, alone := idsIn(strings.Split(traceLog, "\n"))
	if strings.Join(ids, " ") != "AAAAAA1 BBBBBB2" || len(alone) != 2 {
		t.Errorf("%q, %q", ids, alone)
	}
	if why := all[2].To[0].Why; why != "5.7.1 Spam message rejected" {
		t.Errorf("why: %q", why)
	}
}
