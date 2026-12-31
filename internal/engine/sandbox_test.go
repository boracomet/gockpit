package engine

import (
	"slices"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// A program that answers by itself may ask the kernel for the addresses of the server. PHP has no need for it.
func TestSandboxNetlink(t *testing.T) {
	const wide = "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK"
	for kind, want := range map[core.Kind]bool{core.KindNode: true, core.KindPython: true, core.KindPHP: false} {
		if got := slices.Contains(sandbox(&core.Site{ID: 1, Account: "ali", Domain: "a.example", Kind: kind}), wide); got != want {
			t.Errorf("%s: %v", kind, got)
		}
	}
	if slices.Contains(hardened, wide) {
		t.Error("the list for everybody was changed")
	}
}
