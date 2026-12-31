package web

import (
	"github.com/boracomet/gockpit/internal/panel"
)

// Accounts that go from one server of this panel to another one.
func (s *Server) moves() {
	s.do(admin, "/customers/:id/move", func(r *req) (*Done, error) {
		var in struct {
			Server int64 `json:"server"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.Move(r.Request.Context(), r.U, r.id(), in.Server)
		return said("The account is on its way.", "Hesap yola çıktı.").task(id), err
	})
	s.do(admin, "/customers/:id/move/clear", func(r *req) (*Done, error) {
		var in struct {
			Anyway bool `json:"anyway"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.ClearMove(r.Request.Context(), r.U, r.id(), in.Anyway)
		return said("The old copy is being deleted.", "Eski kopya siliniyor.").task(id), err
	})
}

// moved is what somebody whose account went to another server reads about it: what to change, nothing about the servers.
func (r *req) moved() (*panel.Moving, error) {
	m, err := r.P.MoveOf(r.Request.Context(), r.U, 0)
	if err != nil || m == nil || m.State != "moved" && m.State != "away" {
		return nil, err
	}
	return &panel.Moving{User: m.User, At: m.At, State: m.State, Lead: m.Lead}, nil
}

// moving is what the page of an account shows about its server. Only administrators see it.
func (r *req) moving(user int64) (m *panel.Moving, servers []panel.Server, err error) {
	if r.U.Role != panel.Admin {
		return nil, nil, nil
	}
	if servers, err = r.P.Servers(r.Request.Context()); err != nil {
		return nil, nil, err
	}
	m, err = r.P.MoveOf(r.Request.Context(), r.U, user)
	return m, servers, err
}
