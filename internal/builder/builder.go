// Package builder turns a few words and pictures into the pages of a website: plain HTML and one style sheet, without
// scripts and without anything from elsewhere. What somebody writes here is hostile for whoever looks at the preview in
// the panel, so every word goes through html/template and every address is looked at first.
package builder

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// Site is everything somebody made. It lies as a file beside the public folder of the website, so that it travels with
// backups and moves.
type Site struct {
	Name  string `json:"name"`
	Lang  string `json:"lang"`
	Look  string `json:"look"`
	Font  string `json:"font,omitempty"`
	Foot  string `json:"foot,omitempty"`
	Pages []Page `json:"pages"`

	Written []string `json:"written,omitempty"` // the files of the last time it went online
	Online  int64    `json:"online,omitempty"`  // when that was
	Changed int64    `json:"changed,omitempty"`
}

type Page struct {
	Slug  string `json:"slug"` // "" is the first page
	Title string `json:"title"`
	About string `json:"about,omitempty"` // for search engines
	Hide  bool   `json:"hide,omitempty"`  // not in the menu
	Parts []Part `json:"parts"`
}

type Part struct {
	Kind    string `json:"kind"`
	Title   string `json:"title,omitempty"`
	Text    string `json:"text,omitempty"`
	Picture string `json:"picture,omitempty"` // a file in the folder pictures
	Alt     string `json:"alt,omitempty"`     // what the picture shows
	Button  string `json:"button,omitempty"`
	Link    string `json:"link,omitempty"`
	To      string `json:"to,omitempty"`    // for a form: who gets the messages by e-mail
	Carry   string `json:"carry,omitempty"` // for a shop: what delivery costs
	Free    string `json:"free,omitempty"`  // and the sum from which it costs nothing
	Tint    bool   `json:"tint,omitempty"`  // a soft background
	Turn    bool   `json:"turn,omitempty"`  // the picture on the other side
	Items   []Item `json:"items,omitempty"`
}

type Item struct {
	Title   string `json:"title,omitempty"`
	Text    string `json:"text,omitempty"`
	Price   string `json:"price,omitempty"`
	Picture string `json:"picture,omitempty"`
	Link    string `json:"link,omitempty"`
	Stock   string `json:"stock,omitempty"` // in a shop: how many there were when somebody counted, "" when it does not matter
	Lot     string `json:"lot,omitempty"`   // names that count, so that orders are taken off the right one
}

func (i Item) empty() bool { return i == Item{} }

const (
	Pictures = "pictures" // their folder, below the public one
	Style    = "style.css"
	MaxPages = 30
	MaxParts = 40
	MaxItems = 24
)

// Kind is a part somebody can put on a page, with the fields it has.
type Kind struct {
	Name  string    `json:"name"`
	Title core.Text `json:"title"`
	Note  core.Text `json:"note"`
	Has   []string  `json:"has"`             // text, picture, button, turn
	Items []string  `json:"items,omitempty"` // the fields of its entries
}

func (k Kind) With(f string) bool { return slices.Contains(k.Has, f) }
func (k Kind) Each(f string) bool { return slices.Contains(k.Items, f) }

var Kinds = []Kind{
	{"top", core.T("Opening", "Açılış"), core.T("Large words at the top, with a picture and a button.", "En üstte büyük yazı, görsel ve düğme."), []string{"text", "picture", "button"}, nil},
	{"text", core.T("Text", "Metin"), core.T("A heading and some paragraphs.", "Bir başlık ve birkaç paragraf."), []string{"text", "button"}, nil},
	{"beside", core.T("Picture and text", "Görsel ve metin"), core.T("Side by side, one below the other on a phone.", "Yan yana; telefonda alt alta."), []string{"text", "picture", "button", "turn"}, nil},
	{"cards", core.T("Cards", "Kartlar"), core.T("What you offer, each with a few words.", "Sunduklarınız, her biri birkaç kelimeyle."), []string{"text"}, []string{"title", "text", "picture", "link"}},
	{"prices", core.T("Price list", "Fiyat listesi"), core.T("A menu or services with their prices.", "Menü ya da fiyatlarıyla hizmetler."), []string{"text"}, []string{"title", "text", "price"}},
	{"gallery", core.T("Pictures", "Görseller"), core.T("Several pictures in rows.", "Sıra sıra görseller."), []string{"text"}, []string{"title", "picture"}},
	{"questions", core.T("Questions", "Sorular"), core.T("A click on a question opens the answer.", "Soruya tıklanınca yanıtı açılır."), []string{"text"}, []string{"title", "text"}},
	{"words", core.T("What others say", "Başkaları ne diyor"), core.T("Words of your customers, with their names.", "Müşterilerinizin sözleri, adlarıyla."), nil, []string{"title", "text"}},
	{"contact", core.T("Contact", "İletişim"), core.T("Phone, e-mail, address and hours.", "Telefon, e-posta, adres ve saatler."), []string{"text"}, []string{"title", "text"}},
	{"form", core.T("Form", "Form"), core.T("Visitors write to you. You read it here, and by e-mail if you like.", "Ziyaretçiler size yazar. Burada, isterseniz e-postayla da okursunuz."), []string{"text", "send"}, []string{"title"}},
	{"shop", core.T("Small shop", "Küçük mağaza"), core.T("Visitors say how many they want and send an order. You read it here, and by e-mail if you like. They pay you as you agree.", "Ziyaretçiler kaç tane istediğini yazar ve sipariş verir. Burada, isterseniz e-postayla da okursunuz. Ödemeyi aranızda kararlaştırırsınız."), []string{"text", "send"}, []string{"title", "text", "price", "picture"}},
}

func KindOf(name string) (Kind, bool) {
	i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.Name == name })
	if i < 0 {
		return Kind{}, false
	}
	return Kinds[i], true
}

// Look is a set of colours that go together. Words on them are easy to read, see the test.
type Look struct {
	Name   string    `json:"name"`
	Title  core.Text `json:"title"`
	Page   string    `json:"page"`
	Soft   string    `json:"soft"`
	Ink    string    `json:"ink"`
	Dim    string    `json:"dim"`
	Accent string    `json:"accent"`
	On     string    `json:"on"`
	Line   string    `json:"line"`
}

var Looks = []Look{
	{"sea", core.T("Sea", "Deniz"), "#fbfcfd", "#e8f0f7", "#22303c", "#526170", "#2c628f", "#ffffff", "#d5e0ea"},
	{"forest", core.T("Forest", "Orman"), "#fbfcf9", "#e9f1e6", "#25302a", "#55635a", "#356b4a", "#ffffff", "#d7e3d3"},
	{"clay", core.T("Clay", "Toprak"), "#fdfbf8", "#f6ebe0", "#372c25", "#6b5b50", "#9a4f26", "#ffffff", "#ead9c9"},
	{"rose", core.T("Rose", "Gül"), "#fefbfb", "#f8e8ec", "#38272c", "#6d565d", "#a03a5c", "#ffffff", "#eed6dc"},
	{"stone", core.T("Stone", "Taş"), "#fafafa", "#ececee", "#2a2b2f", "#5b5d64", "#3d4048", "#ffffff", "#dcdce0"},
	{"night", core.T("Night", "Gece"), "#1b1f25", "#252b34", "#eef1f5", "#aeb8c5", "#f0b27a", "#2b1d10", "#37404c"},
}

// Font is a family every device has: nothing is loaded from elsewhere.
type Font struct {
	Name  string    `json:"name"`
	Title core.Text `json:"title"`
	Head  string    `json:"-"`
	Body  string    `json:"-"`
}

const (
	sans  = `system-ui, -apple-system, "Segoe UI", Roboto, sans-serif`
	serif = `"Iowan Old Style", "Palatino Linotype", Palatino, Georgia, serif`
	round = `ui-rounded, "SF Pro Rounded", "Hiragino Maru Gothic ProN", Quicksand, Nunito, "Segoe UI", system-ui, sans-serif`
)

var Fonts = []Font{
	{"plain", core.T("Plain", "Sade"), sans, sans},
	{"book", core.T("Like a book", "Kitap gibi"), serif, serif},
	{"mixed", core.T("Book headings, plain text", "Kitap başlıklar, sade metin"), serif, sans},
	{"round", core.T("Round", "Yuvarlak"), round, round},
}

var (
	reSlug    = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	rePicture = regexp.MustCompile(`(?i)^[^./\\\x00-\x1f][^/\\\x00-\x1f]*\.(?:jpe?g|png|webp|avif|gif|svg)$`)
	reLang    = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Z]{2})?$`)
)

// IsPicture tells whether a file can stand on a page.
func IsPicture(name string) bool { return len(name) <= 200 && rePicture.MatchString(name) }

// Slug makes the address of a page out of its title.
func Slug(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.ReplaceAll(title, "İ", "i")) {
		if s, ok := plain[r]; ok {
			b.WriteString(s)
		} else if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	parts := strings.FieldsFunc(b.String(), func(r rune) bool { return r == '-' })
	s := strings.Join(parts, "-")
	return strings.Trim(s[:min(len(s), 60)], "-")
}

var plain = map[rune]string{'ç': "c", 'ğ': "g", 'ı': "i", 'ö': "o", 'ş': "s", 'ü': "u", 'ä': "a", 'ß': "ss", 'é': "e", 'è': "e", 'ê': "e", 'á': "a", 'à': "a", 'â': "a", 'ó': "o", 'í': "i", 'î': "i", 'ú': "u", 'û': "u", 'ñ': "n", '\u0307': "", '\'': "", '’': ""}

// link looks at where a button leads.
func link(s string, pages []Page) (string, error) {
	s = strings.TrimSpace(s)
	bad := core.Bad("link", core.T("Write a page of this site, https://…, an e-mail address or a phone number.", "Bu sitenin bir sayfasını, https://… adresi, e-posta adresi ya da telefon numarası yazın."))
	if s == "" {
		return "", nil
	}
	if len(s) > 1000 || strings.ContainsAny(s, "\\\r\n\t\x00") {
		return "", bad
	}
	name := strings.TrimSuffix(strings.TrimPrefix(s, "/"), ".html")
	for _, p := range pages {
		if name == p.Slug || p.Slug == "" && name == "index" {
			return file(p.Slug), nil
		}
	}
	if d := strings.TrimPrefix(s, "tel:"); regexp.MustCompile(`^\+?[0-9][0-9 ()./-]{4,24}$`).MatchString(d) {
		return "tel:" + regexp.MustCompile(`[^0-9+]`).ReplaceAllString(d, ""), nil
	}
	if d := strings.TrimPrefix(s, "mailto:"); regexp.MustCompile(`^[^\s@:/?&<>"]+@[^\s@:/?&<>"]+\.[^\s@:/?&<>"]+$`).MatchString(d) {
		return "mailto:" + d, nil
	}
	if !strings.Contains(s, "://") && !strings.HasPrefix(s, "/") && strings.Contains(s, ".") && !strings.Contains(strings.SplitN(s, "/", 2)[0], ":") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Scheme != "https" && u.Scheme != "http" && !(u.Scheme == "" && u.Host == "" && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(s, "//")) || u.Scheme != "" && u.Host == "" {
		return "", bad
	}
	return u.String(), nil
}

func file(slug string) string {
	if slug == "" {
		return "index.html"
	}
	return slug + ".html"
}

// File is the name of the page below the public folder.
func (p Page) File() string { return file(p.Slug) }

func words(field string, s *string, most int) error {
	*s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(*s, ""), "\r\n", "\n"))
	if n := utf8.RuneCountInString(*s); n > most {
		return core.Bad(field, core.Tf("This is too long: %d characters, and %d are possible.", "Bu çok uzun: %d karakter, en çok %d olabilir.", n, most))
	}
	return nil
}

func picture(name *string) error {
	*name = strings.TrimSpace(*name)
	if *name != "" && !IsPicture(*name) {
		return core.Bad("picture", core.T("Choose a picture from the list.", "Listeden bir görsel seçin."))
	}
	return nil
}

// Fix puts a site in order and says what cannot stay. Whatever it lets through can be shown.
func (s *Site) Fix() error {
	if err := words("name", &s.Name, 80); err != nil {
		return err
	}
	if s.Name == "" {
		return core.Bad("name", core.T("Give the website a name.", "Web sitesine bir ad verin."))
	}
	if err := words("foot", &s.Foot, 500); err != nil {
		return err
	}
	if s.Lang = strings.TrimSpace(s.Lang); s.Lang == "" {
		s.Lang = "en"
	}
	if !reLang.MatchString(s.Lang) {
		return core.Bad("lang", core.T("Write the language as two letters, such as en or tr.", "Dili iki harfle yazın, örneğin tr ya da en."))
	}
	if s.Look == "" {
		s.Look = Looks[0].Name
	}
	if !slices.ContainsFunc(Looks, func(l Look) bool { return l.Name == s.Look }) {
		return core.Bad("look", core.T("Choose colours from the list.", "Listeden renkleri seçin."))
	}
	if s.Font == "" {
		s.Font = Fonts[0].Name
	}
	if !slices.ContainsFunc(Fonts, func(f Font) bool { return f.Name == s.Font }) {
		return core.Bad("font", core.T("Choose a font from the list.", "Listeden bir yazı tipi seçin."))
	}
	if len(s.Pages) == 0 {
		s.Pages = []Page{{Title: s.Name}}
	}
	if len(s.Pages) > MaxPages {
		return core.Conflict(core.Tf("A website made here has at most %d pages.", "Burada yapılan bir sitede en çok %d sayfa olur.", MaxPages))
	}
	seen := map[string]bool{}
	for i := range s.Pages {
		p := &s.Pages[i]
		if err := words("title", &p.Title, 120); err != nil {
			return err
		}
		if p.Title == "" {
			return core.Bad("title", core.T("Give the page a title.", "Sayfaya bir başlık verin."))
		}
		if err := words("about", &p.About, 300); err != nil {
			return err
		}
		if i == 0 {
			p.Slug = ""
		} else if p.Slug = strings.TrimSpace(p.Slug); p.Slug == "" {
			p.Slug = Slug(p.Title)
		}
		if i > 0 && (!reSlug.MatchString(p.Slug) || len(p.Slug) > 60 || p.Slug == "index") {
			return core.Bad("slug", core.T("Use small letters, digits and hyphens for the address.", "Adres için küçük harf, rakam ve tire kullanın."))
		}
		if seen[p.Slug] {
			return core.Bad("slug", core.Tf("There is already a page %s.", "%s adlı bir sayfa zaten var.", p.Slug))
		}
		seen[p.Slug] = true
	}
	for i := range s.Pages {
		p := &s.Pages[i]
		if p.Parts == nil {
			p.Parts = []Part{}
		}
		if len(p.Parts) > MaxParts {
			return core.Conflict(core.Tf("A page has at most %d parts.", "Bir sayfada en çok %d bölüm olur.", MaxParts))
		}
		for j := range p.Parts {
			if err := p.Parts[j].fix(s.Pages); err != nil {
				return err
			}
		}
	}
	// A hostile file may name other files here, and these are deleted when a page goes away.
	s.Written = slices.DeleteFunc(s.Written, func(n string) bool {
		slug, ok := strings.CutSuffix(n, ".html")
		return n != Sender && (!ok || !reSlug.MatchString(slug))
	})
	return nil
}

func (t *Part) fix(pages []Page) (err error) {
	k, ok := KindOf(t.Kind)
	if !ok {
		return core.Bad("kind", core.T("Choose a part from the list.", "Listeden bir bölüm seçin."))
	}
	for _, f := range []struct {
		name string
		at   *string
		most int
	}{{"title", &t.Title, 200}, {"text", &t.Text, 8000}, {"alt", &t.Alt, 300}, {"button", &t.Button, 60}} {
		if err := words(f.name, f.at, f.most); err != nil {
			return err
		}
	}
	if err := picture(&t.Picture); err != nil {
		return err
	}
	if t.Link, err = link(t.Link, pages); err != nil {
		return err
	}
	if !k.With("picture") {
		t.Picture, t.Alt = "", ""
	}
	if t.To = strings.TrimSpace(t.To); t.To != "" && (!reMail.MatchString(t.To) || len(t.To) > 200) {
		return core.Bad("to", core.T("Write an e-mail address, or leave it empty.", "Bir e-posta adresi yazın ya da boş bırakın."))
	}
	if !k.With("send") {
		t.To = ""
	}
	if !k.With("button") {
		t.Link = ""
		if !k.With("send") {
			t.Button = ""
		}
	}
	if k.With("button") && t.Link == "" && t.Button != "" {
		return core.Bad("link", core.T("Say where the button leads.", "Düğmenin nereye götüreceğini yazın."))
	}
	if len(t.Items) > MaxItems {
		return core.Conflict(core.Tf("A part has at most %d entries.", "Bir bölümde en çok %d öğe olur.", MaxItems))
	}
	for i := range t.Items {
		x := &t.Items[i]
		if err := words("items", &x.Title, 200); err != nil {
			return err
		}
		if err := words("items", &x.Text, 2000); err != nil {
			return err
		}
		if err := words("items", &x.Price, 40); err != nil {
			return err
		}
		if err := picture(&x.Picture); err != nil {
			return err
		}
		if x.Link, err = link(x.Link, pages); err != nil {
			return err
		}
	}
	if k.Name != "shop" {
		for i := range t.Items {
			t.Items[i].Stock, t.Items[i].Lot = "", ""
		}
	}
	t.Items = slices.DeleteFunc(t.Items, Item.empty)
	if k.Items == nil {
		t.Items = nil
	}
	if k.Name == "shop" {
		return t.fixShop()
	}
	t.Carry, t.Free = "", ""
	return nil
}

// Read takes in a file from the folder of a customer.
func Read(text string) (*Site, error) {
	var s Site
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		return nil, core.Conflict(core.T("The file of the site builder is damaged. Begin again, or bring it back from a backup.", "Site oluşturucunun dosyası bozuk. Baştan başlayın ya da yedekten geri getirin.")).With(err)
	}
	return &s, s.Fix()
}

//go:embed page.html style.css send.php
var assets embed.FS

var page = template.Must(template.New("page.html").Funcs(template.FuncMap{
	"paragraphs": paragraphs,
	"address":    func(s string) template.URL { return template.URL(s) }, // only what link let through
	"src":        func(s string) template.URL { return template.URL(Pictures + "/" + url.PathEscape(s)) },
	"lines":      func(s string) []string { return strings.Split(s, "\n") },
	"reach":      reach,
	"formid":     formID,
	"goods":      goods,
	"counted":    (*Site).counted,
	"add":        func(a, b int) int { return a + b },
}).ParseFS(assets, "page.html"))

type block struct {
	List  bool
	Lines []string
}

// paragraphs: an empty line begins a new one, and lines that begin with a hyphen are a list.
func paragraphs(s string) (out []block) {
	for _, p := range strings.Split(s, "\n\n") {
		var b block
		for _, l := range strings.Split(p, "\n") {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			item, list := strings.CutPrefix(l, "- ")
			if len(b.Lines) > 0 && b.List != list {
				out = append(out, b)
				b = block{}
			}
			b.List = list
			b.Lines = append(b.Lines, item)
		}
		if len(b.Lines) > 0 {
			out = append(out, b)
		}
	}
	return out
}

// reach makes a phone number, an e-mail address or a website in the contact part something to press.
func reach(s string) string {
	if strings.Contains(s, "\n") || strings.Contains(s, " ") && !regexp.MustCompile(`^\+?[0-9 ()/-]+$`).MatchString(s) {
		return ""
	}
	to, err := link(s, nil)
	if err != nil || strings.HasPrefix(to, "/") {
		return ""
	}
	return to
}

// HTML is one page, ready for a browser.
func (s *Site) HTML(n int) ([]byte, error) {
	var b bytes.Buffer
	err := page.Execute(&b, map[string]any{"S": s, "P": s.Pages[n], "N": n, "Maker": brand.Name, "W": s.formWords()})
	return b.Bytes(), err
}

const ours = "/* Made with " + brand.Name + ". The next time the pages go online, this file is written anew. */\n"

// Made tells whether a file comes from here, so that nobody loses a page made by hand.
func Made(text string) bool {
	return strings.HasPrefix(text, ours) || strings.HasPrefix(text, phpMark) || strings.Contains(text[:min(len(text), 2000)], `<meta name="generator" content="`+brand.Name+`">`)
}

func (s *Site) CSS() string {
	l, f := Looks[0], Fonts[0]
	for _, x := range Looks {
		if x.Name == s.Look {
			l = x
		}
	}
	for _, x := range Fonts {
		if x.Name == s.Font {
			f = x
		}
	}
	scheme := "light"
	if l.Name == "night" {
		scheme = "dark"
	}
	raw, _ := assets.ReadFile("style.css")
	return fmt.Sprintf(ours+":root { color-scheme: %s; --page: %s; --soft: %s; --ink: %s; --dim: %s; --accent: %s; --on: %s; --line: %s; --head: %s; --body: %s }\n%s",
		scheme, l.Page, l.Soft, l.Ink, l.Dim, l.Accent, l.On, l.Line, f.Head, f.Body, raw)
}

// Files is the whole website: name and content. domain and public say where it will stand.
func (s *Site) Files(domain, public string) (names []string, all map[string]string, err error) {
	all = map[string]string{Style: s.CSS()}
	names = []string{Style}
	for i, p := range s.Pages {
		b, err := s.HTML(i)
		if err != nil {
			return nil, nil, err
		}
		names = append(names, p.File())
		all[p.File()] = string(b)
	}
	if s.HasForm() {
		names = append(names, Sender)
		all[Sender] = s.PHP(domain, public)
	}
	return names, all, nil
}

// Relink changes the buttons that lead to a page when it gets another name or goes away.
func (s *Site) Relink(from, to string) {
	for _, p := range s.Pages {
		for i := range p.Parts {
			if p.Parts[i].Link == from {
				p.Parts[i].Link = to
			}
			for j := range p.Parts[i].Items {
				if p.Parts[i].Items[j].Link == from {
					p.Parts[i].Items[j].Link = to
				}
			}
		}
	}
}

// Find looks a page up by the name of its file or its address.
func (s *Site) Find(name string) int {
	name = strings.TrimSuffix(path.Base("/"+name), ".html")
	return slices.IndexFunc(s.Pages, func(p Page) bool {
		return p.Slug == name || p.Slug == "" && (name == "index" || name == "/")
	})
}
