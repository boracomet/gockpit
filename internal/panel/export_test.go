package panel

import "github.com/boracomet/gockpit/internal/wire"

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
