package panel

import (
	"context"
	"testing"
	"time"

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

func init() { moment = 5 * time.Millisecond }

func (p *Panel) Mend(ctx context.Context) { p.mend(ctx) }

func (p *Panel) Hold(site int64) (func(), error) { return p.hold(site) }

func (p *Panel) RenewAddresses(ctx context.Context) { p.renewAddresses(ctx) }
