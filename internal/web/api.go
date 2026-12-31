package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// The API for other programs: the same things an AI program can do, one address each, with names instead of numbers.
// GET /api describes them in the form of OpenAPI, for the account that asks.

func (s *Server) api() {
	s.router.GET("/api", func(c *gin.Context) {
		c.Request.Header.Set("Accept", "application/json")
		if r := s.program(c, false); r != nil {
			c.JSON(http.StatusOK, r.openAPI())
		}
	})
	s.router.POST("/api/:tool", func(c *gin.Context) {
		c.Request.Header.Set("Accept", "application/json")
		r := s.program(c, true)
		if r == nil {
			return
		}
		i := slices.IndexFunc(tools, func(t tool) bool { return t.name == c.Param("tool") && t.allows(r.U) })
		if i < 0 {
			s.fail(c, core.ErrNotFound)
			return
		}
		args := map[string]any{}
		if c.Request.ContentLength != 0 {
			d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20))
			d.UseNumber()
			if err := d.Decode(&args); err != nil {
				s.fail(c, core.Bad("", core.T("The fields have to be one JSON object.", "Alanlar tek bir JSON nesnesi olmalı.")))
				return
			}
		}
		out, err := r.run(&tools[i], args)
		if err != nil {
			s.fail(c, err)
			return
		}
		if text, ok := out.(string); ok {
			out = gin.H{"text": text}
		}
		c.JSON(http.StatusOK, out)
	})
}

// program lets a program with an app password in, and answers itself when it does not. A website in a browser may not use
// the panel through somebody who is signed in there: only an app password counts, and a page of another address is sent
// away even with one. The description is no secret, so people may open it in their browser.
func (s *Server) program(c *gin.Context, strict bool) *req {
	if o := c.GetHeader("Origin"); o != "" {
		if u, err := url.Parse(o); err != nil || !strings.EqualFold(u.Host, c.Request.Host) {
			s.fail(c, core.ErrDenied)
			return nil
		}
	}
	if strict && c.Request.Context().Value(rootKey{}) == nil && !strings.HasPrefix(c.GetHeader("Authorization"), "Bearer ") {
		c.Header("WWW-Authenticate", "Bearer")
		s.fail(c, core.ErrLogin)
		return nil
	}
	u, err := s.who(c)
	if err != nil {
		if core.AsError(err).Status == http.StatusUnauthorized {
			c.Header("WWW-Authenticate", "Bearer")
		}
		s.fail(c, err)
		return nil
	}
	c.Set("user", u)
	if u.Scope == "" && !u.May(panel.PartAI) {
		s.fail(c, u.Refusal([]string{panel.PartAI}))
		return nil
	}
	return &req{Context: c, s: s, U: u, P: s.P}
}

func (r *req) openAPI() map[string]any {
	fault := func(about string) map[string]any {
		return map[string]any{"description": about, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}}
	}
	paths := map[string]any{}
	for i := range tools {
		t := &tools[i]
		if !t.allows(r.U) {
			continue
		}
		x := t.schema(r.U)
		tag := "change"
		if t.method == http.MethodGet {
			tag = "look"
		}
		paths["/api/"+t.name] = map[string]any{"post": map[string]any{
			"operationId": t.name, "summary": t.about, "tags": []string{tag},
			"requestBody": map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": x["inputSchema"]}}},
			"responses": map[string]any{
				"200": map[string]any{"description": "Done. Work that takes longer than 25 seconds goes on: its number stands in \"task\", and show_work tells how far it is", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{}}}},
				"401": fault("No app password, or one that was taken back"),
				"403": fault("This account may not do that"),
				"404": fault("There is no such thing"),
				"409": fault("Not possible right now, the message says why"),
				"422": fault("A field is not right, \"field\" names it"),
			},
		}}
	}
	return map[string]any{
		"openapi":  "3.1.0",
		"info":     map[string]any{"title": r.P.BrandOf(r.Request.Context(), r.U).Name, "version": brand.Version, "description": "What a program can do here with an app password. An app password is made under Account; it can do what its owner can, or only look."},
		"servers":  []any{map[string]any{"url": "https://" + r.s.aiHost(r)}},
		"security": []any{map[string]any{"app": []string{}}},
		"paths":    paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{"app": map[string]any{"type": "http", "scheme": "bearer", "description": "The app password"}},
			"schemas": map[string]any{"Error": map[string]any{"type": "object", "properties": map[string]any{"error": map[string]any{"type": "object", "properties": map[string]any{
				"status":  map[string]any{"type": "integer"},
				"code":    map[string]any{"type": "string", "description": "Stays the same in every language"},
				"field":   map[string]any{"type": "string"},
				"text":    map[string]any{"type": "string", "description": "For people, in the language of the account"},
				"message": map[string]any{"type": "object", "description": "The same text in every language", "additionalProperties": map[string]any{"type": "string"}},
			}}}}},
		},
	}
}
