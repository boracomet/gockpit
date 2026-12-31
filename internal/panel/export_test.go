package panel

import (
	"context"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/wire"
)

// Pretend replaces what needs the internet until the test ends: whether a name leads here, and the place that gives certificates.
func (p *Panel) Pretend(t *testing.T, here func(name string) bool, order func(names []string) (cert, key string, err error)) {
	reach, get := p.reach, p.orderCert
	t.Cleanup(func() { p.reach, p.orderCert = reach, get })
	p.reach = func(_ context.Context, _ *wire.Client, names []string) (yes, no []string, err error) {
		for _, n := range names {
			if here(n) {
				yes = append(yes, n)
			} else {
				no = append(no, n)
			}
		}
		return yes, no, nil
	}
	p.orderCert = func(_ context.Context, _, _ int64, names []string, _ func(string)) (string, string, error) {
		return order(names)
	}
}

func (p *Panel) RenewAddresses(ctx context.Context) { p.renewAddresses(ctx) }

// Link is what a letter for a new password leads to.
func (p *Panel) Link(t *testing.T, user int64) string {
	path, err := p.resetLink(t.Context(), user, inviteLife)
	if err != nil {
		t.Fatal(err)
	}
	return path[strings.LastIndex(path, "/")+1:]
}

var MailMoves = mailMoves
