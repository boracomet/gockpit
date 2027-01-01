// words keeps the files of the languages that do not stand in the code:
//
//	go run ./cmd/words            what is missing in every language, and sentences that are glued together
//	go run ./cmd/words de         the missing ones of German, a line each: English<tab>Turkish
//	go run ./cmd/words de FILE…   takes in lines "English<tab>translation", and throws out what nobody says any more
package main

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

func main() {
	all, glued, double, err := sentences(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(os.Args) < 2 {
		for _, g := range glued {
			fmt.Println("glued:", g)
		}
		for _, d := range double {
			fmt.Println("double:", d)
		}
		for _, l := range core.Languages[2:] {
			have, err := read(path(l.Code))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Printf("%s: %d of %d missing\n", l.Name, len(missing(all, have)), len(all))
		}
		return
	}
	file := path(os.Args[1])
	have, err := read(file)
	if err == nil && len(os.Args) > 2 {
		err = take(file, all, have, os.Args[2:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, en := range missing(all, have) {
		fmt.Println(core.Escaped.Replace(en) + "\t" + core.Escaped.Replace(all[en]))
	}
}

func path(code string) string { return "internal/core/words/" + code + ".txt" }

func missing(all, have map[string]string) (out []string) {
	for _, en := range slices.Sorted(maps.Keys(all)) {
		if have[en] == "" {
			out = append(out, en)
		}
	}
	return out
}

func read(file string) (map[string]string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for l := range strings.Lines(string(b)) {
		if en, said, ok := strings.Cut(strings.TrimRight(l, "\r\n"), "\t"); ok {
			out[core.Plain.Replace(en)] = core.Plain.Replace(said)
		}
	}
	return out, nil
}

func take(file string, all, have map[string]string, from []string) error {
	for _, f := range from {
		more, err := read(f)
		if err != nil {
			return err
		}
		for en, said := range more {
			switch {
			case all[en] == "":
				fmt.Fprintf(os.Stderr, "nobody says: %q\n", en)
			case said == "" || core.Places(en) != core.Places(said):
				fmt.Fprintf(os.Stderr, "the places differ: %q → %q\n", en, said)
			default:
				have[en] = said
			}
		}
	}
	lines := []string{}
	for en, said := range have {
		if all[en] != "" {
			lines = append(lines, core.Escaped.Replace(en)+"\t"+core.Escaped.Replace(said)+"\n")
		}
	}
	// In the order of the English part, which is not always that of the whole line.
	slices.SortFunc(lines, func(a, b string) int {
		a, _, _ = strings.Cut(a, "\t")
		b, _, _ = strings.Cut(b, "\t")
		return strings.Compare(a, b)
	})
	return os.WriteFile(file, []byte(strings.Join(lines, "")), 0o644)
}

const quoted = `"((?:[^"\\]|\\.)*)"`

var rePage = regexp.MustCompile(`\bt\s+` + quoted + `\s+` + quoted)

// sentences finds everything the panel says in two languages.
func sentences(root string) (all map[string]string, glued, double []string, err error) {
	all = map[string]string{}
	// One English word for two Turkish ones may have two meanings, and the other languages know only one of them.
	add := func(en, tr string) {
		if old := all[en]; old != "" && old != tr {
			double = append(double, fmt.Sprintf("%q: %q, %q", en, old, tr))
		}
		all[en] = tr
	}
	set := token.NewFileSet()
	files := map[string][]*ast.File{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "dist" || n == "site" || n == "node_modules" || p == filepath.Join(root, "cmd", "words")) {
				return filepath.SkipDir
			}
			return nil
		}
		switch {
		case strings.HasSuffix(p, ".html") && strings.Contains(p, "templates"):
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, m := range rePage.FindAllStringSubmatch(string(b), -1) {
				en, err := strconv.Unquote(`"` + m[1] + `"`)
				if err != nil {
					return fmt.Errorf("%s: %q: %w", p, m[1], err)
				}
				tr, err := strconv.Unquote(`"` + m[2] + `"`)
				if err != nil {
					return fmt.Errorf("%s: %q: %w", p, m[2], err)
				}
				add(en, tr)
			}
		case strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go"):
			f, err := parser.ParseFile(set, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files[filepath.Dir(p)] = append(files[filepath.Dir(p)], f)
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	for _, l := range core.Lands() {
		add(l.Name.EN, l.Name.TR)
	}
	for _, pkg := range files {
		say := speakers(pkg)
		for _, f := range pkg {
			ast.Inspect(f, func(n ast.Node) bool {
				var en, tr ast.Expr
				switch x := n.(type) {
				case *ast.CallExpr:
					at, ok := say[name(x.Fun)]
					if !ok || at+1 >= len(x.Args) {
						return true
					}
					en, tr = x.Args[at], x.Args[at+1]
				case *ast.CompositeLit:
					for _, e := range x.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							switch name(kv.Key) {
							case "EN":
								en = kv.Value
							case "TR":
								tr = kv.Value
							}
						}
					}
				case *ast.ValueSpec:
					if len(x.Names) == 1 && x.Names[0].Name == "cmWords" {
						for _, e := range x.Values[0].(*ast.CompositeLit).Elts {
							kv := e.(*ast.KeyValueExpr)
							all[text(kv.Key)] = text(kv.Value)
						}
					}
				}
				if en == nil || tr == nil {
					return true
				}
				a, b := text(en), text(tr)
				if a != "" && b != "" {
					add(a, b)
				} else if sum, ok := en.(*ast.BinaryExpr); ok && sum.Op == token.ADD {
					glued = append(glued, set.Position(en.Pos()).String())
				}
				return true
			})
		}
	}
	slices.Sort(double)
	return all, glued, slices.Compact(double), nil
}

func name(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

// speakers are the functions that take a sentence in English and Turkish, and the place of the first.
func speakers(pkg []*ast.File) map[string]int {
	out := map[string]int{"T": 0, "Tf": 0}
	note := func(name string, t *ast.FuncType) {
		n := 0
		var names []string
		for _, p := range t.Params.List {
			for _, i := range p.Names {
				names = append(names, i.Name)
				n++
			}
		}
		if at := slices.Index(names, "en"); at >= 0 && at+1 < n && strings.HasPrefix(names[at+1], "tr") {
			out[name] = at
		}
	}
	for _, f := range pkg {
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				note(x.Name.Name, x.Type)
			case *ast.Field: // a function that is handed on
				if t, ok := x.Type.(*ast.FuncType); ok {
					for _, i := range x.Names {
						note(i.Name, t)
					}
				}
			case *ast.AssignStmt:
				for i, r := range x.Rhs {
					if l, ok := r.(*ast.FuncLit); ok && i < len(x.Lhs) {
						note(name(x.Lhs[i]), l.Type)
					}
				}
			}
			return true
		})
	}
	return out
}

// text is what a constant says, also one of several parts. "" when it is none.
func text(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			return constant.StringVal(constant.MakeFromLiteral(x.Value, x.Kind, 0))
		}
	case *ast.ParenExpr:
		return text(x.X)
	case *ast.BinaryExpr:
		if a, b := text(x.X), text(x.Y); x.Op == token.ADD && a != "" && b != "" {
			return a + b
		}
	}
	return ""
}
