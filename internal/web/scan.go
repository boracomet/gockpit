package web

import (
	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

func (s *Server) scan() {
	s.get(anyone, "/scan", "scan", func(r *req) (any, error) {
		x, err := r.P.Scan(r.Request.Context(), r.U, r.user())
		if err != nil {
			if core.AsError(err).Code == "conflict" && !wantsJSON(r.Context) {
				return gin.H{"scan": x, "user": r.user(), "problem": core.AsError(err).Msg}, nil
			}
			return nil, err
		}
		t, err := r.P.Person(r.Request.Context(), r.U, r.user())
		if err != nil {
			return nil, err
		}
		var people []panel.User
		if r.U.Staff() {
			people, err = r.P.People(r.Request.Context(), r.U, "")
		}
		return gin.H{"scan": x, "user": r.user(), "people": people, "server": t.Server}, err
	})
	s.do(anyone, "/scan", func(r *req) (*Done, error) {
		id, err := r.P.RunScan(r.Request.Context(), r.U, r.user())
		return said("The scan is running.", "Tarama sürüyor.").task(id), err
	})
	s.do(admin, "/scan/nights", func(r *req) (*Done, error) {
		var in struct {
			On bool `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.ScanNights(r.Request.Context(), r.U, r.server(), in.On)
	})
	s.do(anyone, "/scan/:what", func(r *req) (*Done, error) {
		var in struct {
			Paths []string `json:"paths"`
			Path  string   `json:"path"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Path != "" {
			in.Paths = append(in.Paths, in.Path)
		}
		what := r.Param("what")
		d := map[string]*Done{
			"lock":   said("Locked up. The website cannot reach it any more.", "Kilitlendi. Web sitesi artık ona ulaşamaz."),
			"back":   said("It is back in its place.", "Yerine geri kondu."),
			"fine":   said("The scan will not mention it again.", "Tarama bundan bir daha söz etmez."),
			"remove": said("Deleted.", "Silindi."),
		}[what]
		if d == nil {
			return nil, core.ErrNotFound
		}
		return d, r.P.ScanDo(r.Request.Context(), r.U, r.user(), what, in.Paths)
	})
}
