package engine

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func TestSieveScript(t *testing.T) {
	s, err := sieveScript(core.Mailbox{Address: "a@b.example", Reply: `Bye "now" \ {}; discard;`, Rules: core.MailRules{From: "2026-12-31", Until: "2027-01-05"}}, []string{"a@b.example", "c@b.example"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Bye \"now\" \\ {}; discard;";`, `currentdate :value "ge" "date" "2026-12-31"`, `currentdate :value "le" "date" "2027-01-05"`, `:addresses ["a@b.example", "c@b.example"]`} {
		if !strings.Contains(s, want) {
			t.Errorf("%s is missing in\n%s", want, s)
		}
	}
	if s, err := sieveScript(core.Mailbox{Address: "a@b.example"}, nil); s != "" || err != nil {
		t.Errorf("a mailbox without rules has %q, %v", s, err)
	}
	if _, err := sieveScript(core.Mailbox{Reply: "x", Rules: core.MailRules{Until: `2027-01-05" { discard; }`}}, nil); err == nil {
		t.Error("a day may be anything")
	}
}
