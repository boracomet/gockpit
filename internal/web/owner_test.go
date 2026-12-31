package web

import (
	"net/netip"
	"testing"
)

// Lines as /proc/net/tcp has them: who on this computer holds a connection to the panel.
func TestOwner(t *testing.T) {
	from, to := netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8443")
	for name, c := range map[string]struct {
		line string
		from netip.AddrPort
		to   netip.AddrPort
		want string
	}{
		"head":            {"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode", from, to, ""},
		"root":            {"   3: 0100007F:9C40 0100007F:20FB 01 00000000:00000000 00:00000000 00000000     0        0 91234 1 0000", from, to, "0"},
		"a customer":      {"   3: 0100007F:9C40 0100007F:20FB 01 00000000:00000000 00:00000000 00000000  1001        0 91234 1 0000", from, to, "1001"},
		"our own side":    {"   3: 0100007F:20FB 0100007F:9C40 01 00000000:00000000 00:00000000 00000000     0        0 91234 1 0000", from, to, ""},
		"another port":    {"   3: 0100007F:9C41 0100007F:20FB 01 00000000:00000000 00:00000000 00000000     0        0 91234 1 0000", from, to, ""},
		"already closing": {"   3: 0100007F:9C40 0100007F:20FB 06 00000000:00000000 00:00000000 00000000     0        0 0 1 0000", from, to, ""},
		"without a file":  {"   3: 0100007F:9C40 0100007F:20FB 01 00000000:00000000 00:00000000 00000000     0        0 0 1 0000", from, to, ""},
		"v6":              {"   0: 00000000000000000000000001000000:9C40 00000000000000000000000001000000:20FB 01 00000000:00000000 00:00000000 00000000     0        0 77 1 0000", netip.MustParseAddrPort("[::1]:40000"), netip.MustParseAddrPort("[::1]:8443"), "0"},
		"v4 in v6":        {"   0: 0000000000000000FFFF00000100007F:9C40 0000000000000000FFFF00000100007F:20FB 01 00000000:00000000 00:00000000 00000000  1001        0 77 1 0000", from, netip.MustParseAddrPort("[::ffff:127.0.0.1]:8443"), "1001"},
		"rubbish":         {"   0: zz:1 1:zz 01 a b c 0 0 1", from, to, ""},
	} {
		if got := ownerIn(c.line, c.from, c.to); got != c.want {
			t.Errorf("%s: %q instead of %q", name, got, c.want)
		}
	}
}
