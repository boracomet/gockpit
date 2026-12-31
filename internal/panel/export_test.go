package panel

import (
	"context"

	"github.com/boracomet/gockpit/internal/wire"
)

// Pretend replaces what needs the internet: whether a name leads here, and the place that gives certificates.
func (p *Panel) Pretend(here func(name string) bool, order func(names []string) (cert, key string, err error)) {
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
	p.orderCert = func(_ context.Context, _ int64, names []string, _ func(string)) (string, string, error) {
		return order(names)
	}
}

func (p *Panel) RenewAddresses(ctx context.Context) { p.renewAddresses(ctx) }
