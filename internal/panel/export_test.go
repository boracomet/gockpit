package panel

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/wire"
)

// PutServer puts a second server behind the panel without the handshake.
func (p *Panel) PutServer(name string, c *wire.Client) (int64, error) {
	res, err := p.DB.Exec(`INSERT INTO servers (name, address, pin, created) VALUES (?, 'two.example:8444', 'x', 0)`, name)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clients[id] = c
	return id, err
}

func (p *Panel) FollowMoves() { p.followMoves(p.life) }

// Due counts the sites that are looked at next.
func (p *Panel) Due(ctx context.Context) int {
	all, err := p.dueSites(ctx)
	if err != nil {
		panic(err)
	}
	return len(all)
}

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

func init() { pause = 5 * time.Millisecond }

func (p *Panel) Mend(ctx context.Context) { p.mend(ctx) }

func (p *Panel) Hold(site int64) (func(), error) { return p.hold(site) }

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
