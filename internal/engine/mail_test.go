package engine

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSignedOut(t *testing.T) {
	before := "a@x.test:$6$one:vmail:vmail::/a::\nb@x.test:$6$two:vmail:vmail::/b::\nc@x.test:$6$three:vmail:vmail::/c::\n"
	after := "a@x.test:$6$one:vmail:vmail::/a::userdb_quota_rule=*:storage=5M\nb@x.test:$6$new:vmail:vmail::/b::\nd@x.test:$6$four:vmail:vmail::/d::\n"
	if got := signedOut(before, after); !slices.Equal(got, []string{"b@x.test", "c@x.test"}) {
		t.Errorf("got %v", got)
	}
}

func TestReadQueue(t *testing.T) {
	list, all := readQueue(`{"queue_name": "deferred", "queue_id": "4cXyZ12abcz1Fq", "arrival_time": 1798700000, "message_size": 412, "forced_expire": false, "sender": "info@lab.test", "recipients": [{"address": "a@far.example", "delay_reason": "connect to far.example[192.0.2.1]:25: Connection timed out"}, {"address": "b@far.example"}]}
nonsense
{"queue_name": "active", "queue_id": "4cXyZ22abcz1Fr", "arrival_time": 1798700005, "message_size": 90, "sender": "", "recipients": [{"address": "c@far.example"}]}
`)
	if all != 2 || len(list) != 2 || list[0].To[0].Why == "" || list[0].To[1].Address != "b@far.example" || list[1].Queue != "active" || list[1].From != "" {
		t.Errorf("got %d %+v", all, list)
	}
}

// What the lists take for a note of this server, Postfix has to take out of letters from outside.
func TestOwnNotes(t *testing.T) {
	re, _, _ := strings.Cut(strings.TrimPrefix(ownNotes("mail.kahve.example"), "/"), "/ IGNORE")
	p := regexp.MustCompile("(?i)" + re)
	for s, want := range map[string]bool{
		"Authentication-Results: mail.kahve.example; dmarc=pass":     true,
		"authentication-results:\n\tMAIL.kahve.example ; dmarc=pass": true,
		"Authentication-Results: mx.google.com; dmarc=pass":          false,
		"Authentication-Results: mailxkahve.example; dmarc=pass":     false,
	} {
		if p.MatchString(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}

func TestServiceWhy(t *testing.T) {
	for _, s := range serviceNames {
		if unit := s[0] + ".service"; (unit == doorPHP || unit == doorWeb) != strings.Contains(serviceWhy(s[0]).EN, "in the browser") {
			t.Errorf("%s: %s", s[0], serviceWhy(s[0]).EN)
		}
	}
}
