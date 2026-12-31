package web

import (
	"bytes"
	"net/http"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/boracomet/gockpit/internal/panel"
)

// Pages are written for somebody who may do everything. For all others trim takes out what would only answer "not yours":
// links, buttons, forms and the windows they open. It asks the same list as the check of an address, so no page has to know
// about it, and a page that is new is right from the start. This is for the eye only: the check does the refusing.

// limited tells whether a page has to be trimmed for somebody.
func limited(u *panel.User) bool { return u != nil && (u.Mate != nil || u.ReadOnly || len(u.Off) > 0) }

func trim(page []byte, u *panel.User, at string) ([]byte, error) {
	part := !bytes.HasPrefix(page, []byte("<!doctype"))
	var roots []*html.Node
	var err error
	if part {
		roots, err = html.ParseFragment(bytes.NewReader(page), &html.Node{Type: html.ElementNode, Data: "main", DataAtom: atom.Main})
	} else {
		var root *html.Node
		root, err = html.Parse(bytes.NewReader(page))
		roots = []*html.Node{root}
	}
	if err != nil {
		return nil, err
	}
	t := trimmer{u: u, at: at, gone: map[string]bool{}}
	var out bytes.Buffer
	for _, n := range roots {
		t.node(n)
	}
	for _, n := range roots {
		t.openers(n)
		t.empty(n)
		if err := html.Render(&out, n); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

type trimmer struct {
	u    *panel.User
	at   string          // the address of the page: where a form without one goes
	gone map[string]bool // windows that are no longer there
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func hasClass(n *html.Node, class string) bool {
	v, _ := attr(n, "class")
	return slices.Contains(strings.Fields(v), class)
}

func parentOf(n *html.Node, a atom.Atom) *html.Node {
	for n = n.Parent; n != nil && n.DataAtom != a; n = n.Parent {
	}
	return n
}

// children visits what is below a node. A visit may take the node out.
func children(n *html.Node, f func(*html.Node)) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		f(c)
		c = next
	}
}

func drop(n *html.Node) {
	if n.Parent != nil {
		n.Parent.RemoveChild(n)
	}
}

func (t *trimmer) node(n *html.Node) {
	switch n.DataAtom {
	case atom.A:
		if href, _ := attr(n, "href"); strings.HasPrefix(href, "/") && !opens(t.u, http.MethodGet, href) {
			if hasClass(n, "btn") || hasClass(n, "up") || parentOf(n, atom.Nav) != nil {
				drop(n)
				return
			}
			// The name of a thing stays, only the way to it goes.
			n.Data, n.DataAtom = "span", atom.Span
			n.Attr = slices.DeleteFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "href" })
		}
	case atom.Label:
		if f := fileField(n); f != nil {
			to, ok := attr(f, "data-put")
			if !ok {
				to = "/files/put"
			}
			if !opens(t.u, http.MethodPut, to) {
				drop(n)
				return
			}
		}
	case atom.Section:
		if _, ok := attr(n, "data-files"); ok && !opens(t.u, http.MethodPut, "/files/put") { // nothing can be dropped here
			n.Attr = slices.DeleteFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "data-files" })
		}
	case atom.Button:
		if to, ok := attr(n, "data-action"); ok && !opens(t.u, http.MethodPost, to) {
			drop(n)
			return
		}
	case atom.Form:
		if method, _ := attr(n, "method"); method == "post" && !t.sends(n) {
			if d := parentOf(n, atom.Dialog); d != nil {
				id, _ := attr(d, "id")
				t.gone[id] = true
				drop(d)
			} else if !t.freeze(n) {
				drop(n)
			}
			return
		}
	}
	children(n, t.node)
}

// fileField is the field for a file in a label that looks like a button.
func fileField(label *html.Node) *html.Node {
	for n := range label.Descendants() {
		if kind, _ := attr(n, "type"); n.DataAtom == atom.Input && kind == "file" {
			return n
		}
	}
	return nil
}

// sends tells whether the answer to a form would be more than a refusal.
func (t *trimmer) sends(form *html.Node) bool {
	to, ok := attr(form, "action")
	if !ok {
		if parentOf(form, atom.Dialog) != nil && !t.u.ReadOnly {
			return true // the button that opens the window says where to
		}
		to = t.at
	}
	return opens(t.u, http.MethodPost, to)
}

// freeze leaves the fields of a form to be read, for somebody who may see the settings and not change them. It says false
// when the form has none.
func (t *trimmer) freeze(form *html.Node) bool {
	fields := false
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		switch n.DataAtom {
		case atom.Button:
			drop(n)
			return
		case atom.Input, atom.Select, atom.Textarea:
			if kind, _ := attr(n, "type"); kind == "password" {
				if p := n.Parent; p != nil && hasClass(p, "field") {
					drop(p)
				} else {
					drop(n)
				}
				return
			} else if kind != "hidden" {
				fields = true
				how := "disabled"
				if n.DataAtom == atom.Textarea { // long texts have to be scrolled
					how = "readonly"
				}
				n.Attr = append(n.Attr, html.Attribute{Key: how})
			}
		}
		children(n, visit)
	}
	visit(form)
	form.Attr = slices.DeleteFunc(form.Attr, func(a html.Attribute) bool { return a.Key == "action" || a.Key == "method" })
	return fields
}

// openers takes out the buttons for windows that are gone.
func (t *trimmer) openers(n *html.Node) {
	if id, ok := attr(n, "data-open"); ok && t.gone[id] {
		drop(n)
		return
	}
	children(n, t.openers)
}

// empty takes out rows for buttons that have none left.
func (t *trimmer) empty(n *html.Node) {
	children(n, t.empty)
	if hasClass(n, "acts") && n.Parent != nil && !slices.ContainsFunc(slices.Collect(n.ChildNodes()), func(c *html.Node) bool {
		return c.Type == html.ElementNode || strings.TrimSpace(c.Data) != ""
	}) {
		drop(n)
	}
}
