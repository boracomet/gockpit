package panel

import (
	"net/mail"
	"testing"
)

// The panel of a server without a name writes letters too.
func TestMailHost(t *testing.T) {
	for host, want := range map[string]string{"panel.example.com": "panel.example.com", "203.0.113.5": "[203.0.113.5]", "2001:db8::1": "[IPv6:2001:db8::1]"} {
		got := mailHost(host)
		if got != want {
			t.Errorf("%s: %s", host, got)
		}
		if _, err := mail.ParseAddress((&mail.Address{Name: "Panel", Address: "panel@" + got}).String()); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
}
