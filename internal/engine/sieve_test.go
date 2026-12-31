package engine

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func TestSieveScript(t *testing.T) {
	box := core.Mailbox{Address: "a@b.example", Reply: `Bye "now" \ {}; discard;`, Rules: core.MailRules{From: "2026-12-31", Until: "2027-01-05",
		Spam:    core.SpamRules{Allow: []string{"friend@x.example", "y.example"}, Block: []string{"@bad.example"}},
		Filters: []core.MailFilter{{In: "subject", Has: `Fatura "x"`, Do: "move", To: "Muhasebe/2026"}, {In: "to", Has: "satis@", Do: "forward", To: "z@x.example"}, {In: "from", Has: "news", Do: "trash"}}}}
	s, err := sieveScript(box, core.SpamRules{Strength: "strict", Block: []string{"friend@x.example"}}, []string{"a@b.example", "c@b.example"})
	if err != nil {
		t.Fatal(err)
	}
	last := 0
	for _, want := range []string{ // in this order
		`if anyof(address :domain :is "from" ["bad.example"], address :domain :matches "from" ["*.bad.example"]) { fileinto :create "Junk"; stop; }`,
		`elsif allof(anyof(address :is "from" ["friend@x.example"], address :domain :is "from" ["y.example"], address :domain :matches "from" ["*.y.example"]), not header :contains "Authentication-Results" "dmarc=fail") {}`,
		`elsif anyof(address :is "from" ["friend@x.example"]) { fileinto :create "Junk"; stop; }`,
		`elsif header :contains "X-Spam-Level" "***" { fileinto`,
		`currentdate :value "ge" "date" "2026-12-31", currentdate :value "le" "date" "2027-01-05"`, `:addresses ["a@b.example", "c@b.example"]`, `"Bye \"now\" \\ {}; discard;";`,
		`if header :contains "subject" "Fatura \"x\"" { fileinto :create "Muhasebe/2026"; stop; }`, `if header :contains ["to", "cc"] "satis@" { redirect :copy "z@x.example"; }`, `if header :contains "from" "news" { fileinto :create "Trash"; stop; }`,
	} {
		at := strings.Index(s, want)
		if at < last {
			t.Errorf("%s is missing or in the wrong place in\n%s", want, s)
		}
		last = max(at, last)
	}
	if s, err := sieveScript(core.Mailbox{Address: "a@b.example"}, core.SpamRules{}, nil); !strings.Contains(s, `if header :contains "X-Spam-Level" "******"`) || err != nil {
		t.Errorf("a mailbox without rules has %q, %v", s, err)
	}
	if s, _ := sieveScript(core.Mailbox{Address: "a@b.example", Rules: core.MailRules{Spam: core.SpamRules{Strength: "off"}}}, core.SpamRules{Strength: "strict"}, nil); strings.Contains(s, "Junk") {
		t.Errorf("off is not off: %s", s)
	}
	for name, r := range map[string]core.MailRules{"day": {Until: `2027-01-05" { discard; }`}, "folder": {Filters: []core.MailFilter{{In: "from", Has: "x", Do: "move", To: "../../etc"}}}, "address": {Filters: []core.MailFilter{{In: "from", Has: "x", Do: "forward", To: "nobody"}}}, "place": {Filters: []core.MailFilter{{In: `x" "y`, Has: "x", Do: "trash"}}}, "line": {Filters: []core.MailFilter{{In: "from", Has: "x\n", Do: "x"}}}, "sender": {Spam: core.SpamRules{Allow: []string{`a"b`}}}} {
		if _, err := sieveScript(core.Mailbox{Reply: "x", Rules: r}, core.SpamRules{}, nil); err == nil {
			t.Errorf("%s may be anything", name)
		}
	}
}
