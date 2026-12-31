package panel

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/stand/pgtest"
	"github.com/boracomet/gockpit/internal/store"
)

// Every statement in this package has to be understood by both databases, also those no other test comes across.
func TestStatements(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset, consts, parsed := token.NewFileSet(), map[string]ast.Expr{}, []*ast.File{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		a, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, a)
		for _, d := range a.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
				for _, s := range g.Specs {
					v := s.(*ast.ValueSpec)
					for i, n := range v.Names {
						if i < len(v.Values) {
							consts[n.Name] = v.Values[i]
						}
					}
				}
			}
		}
	}
	var text func(ast.Expr) (string, bool)
	text = func(e ast.Expr) (string, bool) {
		switch e := e.(type) {
		case *ast.BasicLit:
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		case *ast.Ident:
			if c, ok := consts[e.Name]; ok {
				return text(c)
			}
		case *ast.BinaryExpr:
			a, ok := text(e.X)
			b, ok2 := text(e.Y)
			return a + b, ok && ok2
		}
		return "", false
	}
	start := regexp.MustCompile(`^\s*(SELECT .* FROM|INSERT INTO|UPDATE|DELETE FROM) `)
	all := map[string]string{}
	for _, a := range parsed {
		ast.Inspect(a, func(n ast.Node) bool {
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			if _, name := e.(*ast.Ident); name {
				return true
			}
			q, ok := text(e)
			if ok && start.MatchString(q) && !strings.HasSuffix(q, " ") && !strings.Contains(q, "pg_") && !strings.Contains(q, "information_schema") {
				all[q] = fset.Position(e.Pos()).String()
			}
			return !ok // a part of a text is no statement of its own
		})
	}
	if len(all) < 90 {
		t.Fatalf("only %d statements were found", len(all))
	}
	try := func(t *testing.T, at string) {
		db, err := store.Open(t.Context(), at)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for q, where := range all {
			if s, err := db.PrepareContext(t.Context(), q); err != nil {
				t.Errorf("%s: %v\n%s", where, err, q)
			} else {
				_ = s.Close()
			}
		}
	}
	t.Run("sqlite", func(t *testing.T) { try(t, filepath.Join(t.TempDir(), "panel.db")) })
	t.Run("postgres", func(t *testing.T) {
		at, drop, err := pgtest.New()
		if err != nil {
			t.Fatal(err)
		}
		if at == "" {
			t.Skip("GOCKPIT_TEST_DATABASE names no PostgreSQL server")
		}
		defer drop()
		try(t, at)
	})
}
