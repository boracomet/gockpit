package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
	"github.com/boracomet/gockpit/internal/panel"
)

// The files, in two windows side by side. What is chosen in one goes to the other with one key.

type window struct {
	user   int64
	path   string
	bin    bool
	files  []files.File
	gone   []files.Gone
	can    bool
	err    string
	at     int
	marked map[string]bool
	want   string // the cursor goes here once it is loaded
	shown  []string
}

type windows struct {
	w      [2]window
	on     int
	hidden bool // hidden files are shown
	wait   int  // windows that still load
	places []panel.FilePlace
}

type (
	filled struct {
		i      int
		user   int64
		own    int64 // the number behind user, which is 0 for the own account
		path   string
		bin    bool
		folder files.Folder
		gone   []files.Gone
		err    error
	}
	placed struct {
		all  []panel.FilePlace
		open bool // somebody waits for the list
	}
	read struct { // a text to look at
		title string
		lines []string
		err   error
	}
	found struct {
		user int64
		hits files.Hits
		err  error
	}
	drafted struct {
		d   *api.Draft
		err error
	}
	written drafted
)

func newWindows() windows {
	w := window{path: "sites", marked: map[string]bool{}}
	v := windows{w: [2]window{w, w}}
	v.w[1].marked = map[string]bool{}
	return v
}

// here tells whether the page with the files is open.
func (m *model) here() bool { return m.pages[m.page].files }

func (m *model) win() *window { return &m.duo.w[m.duo.on] }

func fileAt(what string, user int64, kv ...string) string {
	q := url.Values{}
	if user != 0 {
		q.Set("user", itoa(user))
	}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Add(kv[i], kv[i+1])
	}
	return "/files" + what + "?" + q.Encode()
}

func (m *model) fill(i int) tea.Cmd {
	w := m.duo.w[i]
	return func() tea.Msg {
		f := filled{i: i, user: w.user, own: w.user, path: w.path, bin: w.bin}
		var who struct {
			User int64 `json:"user"`
		}
		var raw json.RawMessage
		at, to := fileAt("", w.user, "path", w.path), any(&f.folder)
		if w.bin {
			at, to = fileAt("/bin", w.user), &struct{ Files *[]files.Gone }{&f.gone}
		}
		if f.err = m.c.Get(m.ctx, at, &raw); f.err == nil {
			f.err = errors.Join(json.Unmarshal(raw, to), json.Unmarshal(raw, &who))
			f.own = who.User
		}
		return f
	}
}

func (m *model) fillBoth() tea.Cmd {
	m.loading, m.duo.wait = true, 2
	all := []tea.Cmd{m.fill(0), m.fill(1)}
	if m.duo.places == nil {
		all = append(all, m.whose(false))
	}
	return tea.Batch(all...)
}

func (m *model) whose(open bool) tea.Cmd {
	return func() tea.Msg {
		l := []panel.FilePlace{}
		_ = m.c.Get(m.ctx, "/files/places", &l) // without it one still walks through the folders
		return placed{l, open}
	}
}

func (m *model) filled(f filled) tea.Cmd {
	if m.duo.wait = max(0, m.duo.wait-1); m.duo.wait == 0 {
		m.loading = false
	}
	w := &m.duo.w[f.i]
	if w.user != f.user && w.user != f.own || w.path != f.path || w.bin != f.bin {
		return nil // somebody has gone on meanwhile
	}
	w.user = f.own
	if w.want == "" {
		w.want = w.name()
	}
	w.err, w.files, w.gone, w.can = "", f.folder.Files, f.gone, f.folder.Can
	if f.err != nil {
		w.err = core.AsError(f.err).Msg.In(m.c.Locale)
	}
	names := m.names(f.i)
	for n := range w.marked {
		if !slices.Contains(names, n) {
			delete(w.marked, n)
		}
	}
	if i := slices.Index(names, w.want); i >= 0 {
		w.at = i
	}
	w.at, w.want = max(0, min(w.at, len(names)-1)), ""
	if m.duo.wait == 0 {
		return m.again()
	}
	return nil
}

// names are the things a window shows, from the top. "" is the way up. In the bin they are ids.
func (m *model) names(i int) (out []string) {
	w := &m.duo.w[i]
	fits := func(n string) bool {
		return i != m.duo.on || m.filter == "" || strings.Contains(strings.ToLower(files.Look(n)), strings.ToLower(m.filter))
	}
	if w.bin || w.path != "." {
		out = append(out, "")
	}
	for _, g := range w.gone {
		if fits(g.Name) {
			out = append(out, g.ID)
		}
	}
	for _, f := range w.files {
		if (m.duo.hidden || !strings.HasPrefix(f.Name, ".")) && fits(f.Name) {
			out = append(out, f.Name)
		}
	}
	w.shown = out
	return out
}

func (w *window) name() string {
	if w.at < len(w.shown) {
		return w.shown[w.at]
	}
	return ""
}

func (w *window) file(name string) files.File {
	if i := slices.IndexFunc(w.files, func(f files.File) bool { return f.Name == name }); i >= 0 && name != "" {
		return w.files[i]
	}
	return files.File{}
}

// chosen are the marked things, or the one under the cursor.
func (m *model) chosen() (out []string) {
	w := m.win()
	for _, n := range m.names(m.duo.on) {
		if w.marked[n] {
			out = append(out, n)
		}
	}
	if len(out) == 0 && w.name() != "" {
		out = []string{w.name()}
	}
	if !w.bin {
		for i, n := range out {
			out[i] = path.Join(w.path, n)
		}
	}
	return out
}

// walk opens another folder in the window that has the cursor.
func (m *model) walk(user int64, p, want string) tea.Cmd {
	w := m.win()
	w.user, w.path, w.bin, w.want, w.at, w.marked = user, p, false, want, 0, map[string]bool{}
	w.files, w.gone, w.shown = nil, nil, nil
	m.filter = ""
	m.loading, m.duo.wait = true, m.duo.wait+1
	return m.fill(m.duo.on)
}

func (m *model) up() tea.Cmd {
	w := m.win()
	if w.bin {
		return m.walk(w.user, w.path, "")
	}
	if w.path == "." {
		return nil
	}
	return m.walk(w.user, path.Dir(w.path), path.Base(w.path))
}

func (m *model) enter() tea.Cmd {
	w := m.win()
	n := w.name()
	switch f := w.file(n); {
	case w.bin && n != "":
		return m.offer(m.t("In the bin", "Çöp kutusunda"), m.binActs())
	case n == "":
		return m.up()
	case f.Dir:
		return m.walk(w.user, path.Join(w.path, n), "")
	}
	return m.offer("", m.fileActs())
}

func (m *model) offer(head string, acts []action) tea.Cmd {
	if len(acts) > 0 {
		m.menu, m.pick, m.head, m.message = acts, 0, head, ""
	}
	return nil
}

// order sends an operation of the file manager for what is chosen now. Later the cursor may stand somewhere else.
func (m *model) order(op string, user int64, in map[string]any, more func(v map[string]string, in map[string]any)) func(context.Context, map[string]string) (api.Done, error) {
	return func(ctx context.Context, v map[string]string) (api.Done, error) {
		body := map[string]any{}
		for k, x := range in {
			body[k] = x
		}
		if more != nil {
			more(v, body)
		}
		if e := v["exists"]; e != "" {
			body["exists"] = e
		}
		return m.c.Post(ctx, fileAt("/"+op, user), body)
	}
}

func (m *model) carry(op string) action {
	from, to := m.win(), &m.duo.w[1-m.duo.on]
	title := core.T("Copy to the other window", "Diğer pencereye kopyala")
	if op == "move" {
		title = core.T("Move to the other window", "Diğer pencereye taşı")
	}
	in := map[string]any{"paths": m.chosen(), "to": to.path}
	if to.user != from.user {
		in["into"] = to.user
	}
	a := action{title: title, exists: true, do: m.order(op, from.user, in, nil)}
	if to.bin {
		a.do = func(context.Context, map[string]string) (api.Done, error) {
			return api.Done{}, core.Conflict(core.T("The other window shows the bin.", "Diğer pencere çöp kutusunu gösteriyor."))
		}
	}
	return a
}

func (m *model) binActs() []action {
	w := m.win()
	in := map[string]any{"paths": m.chosen()}
	return []action{
		{title: core.T("Put back", "Geri koy"), exists: true, do: m.order("restore", w.user, in, nil)},
		{title: core.T("Delete for good…", "Kalıcı sil…"), ask: core.T("This does not come back.", "Bu geri gelmez."), do: m.order("empty", w.user, in, nil)},
		{title: core.T("Empty the bin…", "Çöp kutusunu boşalt…"), ask: core.T("Everything in the bin is deleted for good.", "Çöp kutusundaki her şey kalıcı olarak silinir."), do: m.order("empty", w.user, map[string]any{}, nil)},
	}
}

func (m *model) rename() action {
	w := m.win()
	n := w.name()
	return action{title: core.T("Rename", "Yeniden adlandır"), exists: true, fields: []field{{key: "name", label: core.T("New name", "Yeni ad"), value: n}}, do: m.order("move", w.user, map[string]any{"path": path.Join(w.path, n)}, func(v map[string]string, in map[string]any) {
		in["to"] = path.Join(w.path, strings.ReplaceAll(v["name"], "/", "_"))
	})}
}

func (m *model) remove() action {
	return action{title: core.T("Delete", "Sil"), do: m.order("remove", m.win().user, map[string]any{"paths": m.chosen()}, nil)}
}

func (m *model) fileActs() []action {
	w := m.win()
	n := w.name()
	if n == "" || w.bin {
		return nil
	}
	f, user, at, all := w.file(n), w.user, path.Join(w.path, n), m.chosen()
	many := len(all) > 1
	var acts []action
	if !f.Dir && !many {
		acts = append(acts,
			action{title: core.T("Look at it", "Göster"), here: func(map[string]string) tea.Cmd { return m.look(user, at) }},
			action{title: core.T("Edit", "Düzenle"), here: func(map[string]string) tea.Cmd { return m.edit(user, at) }})
	}
	if files.KindOf(n) != "" && !f.Dir && !many {
		acts = append(acts,
			action{title: core.T("Look into the archive", "Arşivin içine bak"), here: func(map[string]string) tea.Cmd { return m.peek(user, at) }},
			action{title: core.T("Unpack here", "Buraya aç"), exists: true, do: m.order("unpack", user, map[string]any{"path": at, "to": w.path}, nil)})
	}
	acts = append(acts, m.carry("copy"), m.carry("move"))
	if !many {
		acts = append(acts, m.rename())
	}
	name := n
	if many {
		if name = path.Base(w.path); name == "." {
			name = "files"
		}
	}
	mode := f.Mode
	usual := []option{{"644", m.t("644  files everybody may read", "644  herkesin okuyabildiği dosyalar")}, {"600", m.t("600  files only for the website itself", "600  yalnızca sitenin kendisine açık dosyalar")}, {"755", m.t("755  folders and programs", "755  klasörler ve programlar")}, {"700", m.t("700  folders only for the website itself", "700  yalnızca sitenin kendisine açık klasörler")}}
	if !slices.ContainsFunc(usual, func(o option) bool { return o.value == mode }) {
		usual = append([]option{{mode, mode}}, usual...)
	}
	return append(acts,
		action{title: core.T("Duplicate", "Çoğalt"), do: m.order("copy", user, map[string]any{"paths": all, "to": w.path, "exists": "both"}, nil)},
		action{title: core.T("Make an archive", "Arşiv yap"), exists: true, fields: []field{{key: "to", label: core.T("Name", "Ad"), value: name + ".zip", hint: core.T("name.zip, name.tar.gz or name.tar.zst", "ad.zip, ad.tar.gz ya da ad.tar.zst")}}, do: m.order("pack", user, map[string]any{"paths": all}, func(v map[string]string, in map[string]any) { in["to"] = path.Join(w.path, v["to"]) })},
		action{title: core.T("Rights", "İzinler"), fields: []field{{key: "mode", label: core.T("Who may read and write it", "Kim okuyup yazabilir"), value: mode, options: usual}, {key: "deep", label: core.T("Everything below it as well", "Altındaki her şey de"), options: yesNo(m.c.Locale)}}, do: m.order("chmod", user, map[string]any{"paths": all}, func(v map[string]string, in map[string]any) { in["mode"], in["deep"] = v["mode"], v["deep"] == "on" })},
		action{title: core.T("Repair the owner", "Sahibini onar"), do: m.order("own", user, map[string]any{"paths": all}, nil)},
		action{title: core.T("Properties", "Özellikler"), here: func(map[string]string) tea.Cmd { return m.info(user, at) }},
		m.remove(),
		action{title: core.T("Delete for good…", "Kalıcı sil…"), ask: core.T("This does not come back.", "Bu geri gelmez."), do: m.order("remove", user, map[string]any{"paths": all, "forever": true}, nil)},
	)
}

func (m *model) newActs() []action {
	w := m.win()
	if w.bin {
		return nil
	}
	user, at := w.user, w.path
	name := []field{{key: "name", label: core.T("Name", "Ad")}}
	in := func(v map[string]string, in map[string]any) { in["path"] = path.Join(at, v["name"]) }
	return []action{
		{title: core.T("New folder", "Yeni klasör"), fields: name, do: m.order("mkdir", user, nil, in)},
		{title: core.T("New file", "Yeni dosya"), fields: name, do: m.order("write", user, map[string]any{"mark": "new", "text": ""}, in)},
		{title: core.T("Load from an address", "Adresten indir"), exists: true, fields: []field{{key: "url", label: core.T("Address", "Adres"), value: "https://"}}, do: m.order("fetch", user, map[string]any{"to": at}, func(v map[string]string, in map[string]any) { in["url"] = v["url"] })},
	}
}

func (m *model) placeActs() []action {
	acts := []action{{title: core.T("Write a folder…", "Klasör yaz…"), fields: []field{{key: "path", label: core.T("Folder", "Klasör"), value: m.win().path}}, here: func(v map[string]string) tea.Cmd {
		return m.walk(m.win().user, path.Clean("/" + v["path"])[1:], "")
	}}}
	for _, p := range m.duo.places {
		for _, s := range p.Sites {
			t := s.Name
			if len(m.duo.places) > 1 {
				t += "  ·  " + p.Name
			}
			acts = append(acts, action{title: core.Text{EN: t, TR: t}, here: func(map[string]string) tea.Cmd { return m.walk(p.User, s.Path, "") }})
		}
	}
	return acts
}

// look shows a text without an editor. What a terminal would obey is taken out: this may be root, and the file is not.
func (m *model) look(user int64, at string) tea.Cmd {
	return m.fetch(files.Look(path.Base(at)), func() ([]string, error) {
		var t files.Text
		if err := m.c.Get(m.ctx, fileAt("/edit", user, "path", at), &t); err != nil {
			return nil, err
		}
		return strings.Split(t.Text, "\n"), nil
	})
}

func (m *model) peek(user int64, at string) tea.Cmd {
	return m.fetch(files.Look(path.Base(at)), func() ([]string, error) {
		var v files.Peek
		if err := m.c.Get(m.ctx, fileAt("/peek", user, "path", at), &v); err != nil {
			return nil, err
		}
		out := []string{fmt.Sprintf(m.t("%d files, %s when unpacked", "%d dosya, açılınca %s"), v.Count, size(v.Bytes)), ""}
		for _, e := range v.Files {
			s := size(e.Size)
			if e.Dir {
				s = ""
			}
			out = append(out, pad(s, 12)+files.Look(e.Name))
		}
		return out, nil
	})
}

func (m *model) info(user int64, at string) tea.Cmd {
	return m.fetch(files.Look(path.Base(at)), func() ([]string, error) {
		var i files.Info
		var s files.Size
		if err := m.c.Get(m.ctx, fileAt("/info", user, "path", at), &i); err != nil {
			return nil, err
		}
		if err := m.c.Get(m.ctx, fileAt("/size", user, "path", at), &s); err != nil {
			return nil, err
		}
		put := func(en, tr, v string) string { return pad(m.t(en, tr), 14) + v }
		out := []string{put("Place", "Yer", files.Look(i.Path)), put("Size", "Boyut", size(s.Bytes))}
		if i.Dir {
			out = append(out, put("In it", "İçinde", fmt.Sprintf(m.t("%d files, %d folders", "%d dosya, %d klasör"), s.Files, s.Folders)))
		}
		if i.Link {
			out = append(out, put("Leads to", "Gittiği yer", files.Look(i.To)))
		}
		out = append(out, put("Rights", "İzinler", i.Mode), put("Changed", "Değişti", when(i.At)))
		if i.Owner != "" {
			out = append(out, put("Belongs to", "Sahibi", i.Owner))
		}
		return out, nil
	})
}

func (m *model) fetch(title string, f func() ([]string, error)) tea.Cmd {
	m.busy = true
	return func() tea.Msg {
		l, err := f()
		return read{title, l, err}
	}
}

func (m *model) find() action {
	user, at := m.win().user, m.win().path
	return action{title: core.T("Search below this folder", "Bu klasörün altında ara"), fields: []field{{key: "name", label: core.T("Name", "Ad"), hint: core.T("* stands for anything", "* herhangi bir şey demektir")}, {key: "text", label: core.T("Text in the file", "Dosyanın içindeki metin")}}, here: func(v map[string]string) tea.Cmd {
		m.busy = true
		return func() tea.Msg {
			f := found{user: user}
			f.err = m.c.Get(m.ctx, fileAt("/find", user, "path", at, "name", v["name"], "text", v["text"]), &f.hits)
			return f
		}
	}}
}

func (m *model) found(f found) {
	if m.busy = false; f.err != nil {
		m.say(f.err)
		return
	}
	acts := []action{}
	for _, h := range f.hits.Hits {
		t := files.Look(h.Path)
		if h.Line > 0 {
			t += fmt.Sprintf(":%d  %s", h.Line, files.Look(h.Text))
		}
		acts = append(acts, action{title: core.Text{EN: t, TR: t}, here: func(map[string]string) tea.Cmd { return m.walk(f.user, path.Dir(h.Path), path.Base(h.Path)) }})
	}
	if len(acts) == 0 {
		m.message, m.bad = m.t("Nothing found.", "Bulunamadı."), false
		return
	}
	head := m.t("Found", "Bulunanlar")
	if f.hits.More {
		head += " · " + m.t("there is more", "daha fazlası var")
	}
	m.offer(head, acts)
}

func (m *model) say(err error) { m.message, m.bad = core.AsError(err).Msg.In(m.c.Locale), true }

func (m *model) edit(user int64, at string) tea.Cmd {
	m.busy = true
	return func() tea.Msg {
		d, err := m.c.Draft(m.ctx, user, at)
		return drafted{d, err}
	}
}

func (m *model) drafted(x drafted) tea.Cmd {
	if m.busy = false; x.err != nil {
		m.say(x.err)
		return nil
	}
	m.drafts = append(m.drafts, x.d)
	e, err := x.d.Editor()
	if err != nil {
		x.d.Close()
		m.say(err)
		return nil
	}
	return tea.ExecProcess(e, func(err error) tea.Msg { return written{x.d, err} })
}

func (m *model) written(x written) tea.Cmd {
	if x.err == nil {
		var is bool
		if is, x.err = x.d.Changed(); x.err == nil && !is {
			x.d.Close()
			m.message, m.bad = m.t("Nothing changed.", "Değişiklik yok."), false
			return nil
		}
	}
	if x.err != nil {
		x.d.Close()
		m.say(core.Conflict(core.T("The editor ended with a mistake, so nothing was saved.", "Düzenleyici hatayla kapandı, hiçbir şey kaydedilmedi.")))
		return nil
	}
	save := func(force bool) action {
		return action{title: core.T("Save it all the same", "Yine de kaydet"), do: func(ctx context.Context, _ map[string]string) (api.Done, error) {
			d, err := x.d.Save(ctx, force)
			if err == nil {
				x.d.Close()
			}
			return d, err
		}}
	}
	first := save(false)
	first.or = []action{
		{title: core.T("Go on writing", "Yazmaya devam et"), here: func(map[string]string) tea.Cmd { return m.drafted(drafted{d: x.d}) }},
		save(true),
		{title: core.T("Throw my text away", "Metnimi at"), here: func(map[string]string) tea.Cmd { x.d.Close(); return nil }},
	}
	return m.open(first)
}

func (m *model) fileKey(s string) tea.Cmd {
	w := m.win()
	names := m.names(m.duo.on)
	act := func(a action) tea.Cmd {
		if len(m.chosen()) == 0 || w.bin {
			return nil
		}
		return m.open(a)
	}
	switch s {
	case "q", "f10":
		return tea.Quit
	case "esc":
		if m.filter == "" && len(w.marked) > 0 {
			w.marked = map[string]bool{}
		}
		m.filter, m.message = "", ""
	case "up", "k":
		w.at = max(0, w.at-1)
	case "down", "j":
		w.at = max(0, min(len(names)-1, w.at+1))
	case "pgup":
		w.at = max(0, w.at-10)
	case "pgdown":
		w.at = max(0, min(len(names)-1, w.at+10))
	case "home":
		w.at = 0
	case "end":
		w.at = max(0, len(names)-1)
	case "tab":
		m.duo.on, m.filter = 1-m.duo.on, ""
		m.names(0)
		m.names(1)
	case "shift+tab":
		return m.goTo(m.page - 1)
	case "enter", "right", "l":
		return m.enter()
	case "left", "h", "backspace":
		return m.up()
	case "space", "insert":
		if n := w.name(); n != "" {
			if w.marked[n] = !w.marked[n]; !w.marked[n] {
				delete(w.marked, n)
			}
		}
		w.at = max(0, min(len(names)-1, w.at+1))
	case "a", "ctrl+a":
		all := len(w.marked) > 0
		w.marked = map[string]bool{}
		for _, n := range names {
			if n != "" && !all {
				w.marked[n] = true
			}
		}
	case "/":
		m.typing, m.filter = true, ""
	case "r":
		return m.load()
	case ".":
		m.duo.hidden = !m.duo.hidden
		m.names(m.duo.on)
		w.at = max(0, slices.Index(w.shown, w.name()))
	case "p":
		m.busy = true
		return m.whose(true)
	case "g":
		return m.open(m.placeActs()[0])
	case "f":
		return m.open(m.find())
	case "b":
		if w.bin {
			return m.up()
		}
		m.walk(w.user, w.path, "")
		w.bin = true
		return m.fill(m.duo.on)
	case "n", "+", "f7":
		return m.offer(m.t("New", "Yeni"), m.newActs())
	case "m", "f6":
		return act(m.carry("move"))
	case "c", "f5":
		return act(m.carry("copy"))
	case "R", "f2":
		return act(m.rename())
	case "d", "delete", "f8":
		if w.bin {
			return m.offer(m.t("In the bin", "Çöp kutusunda"), m.binActs())
		}
		return act(m.remove())
	case "v", "f3":
		if n := w.name(); n != "" && !w.bin && !w.file(n).Dir {
			return m.look(w.user, path.Join(w.path, n))
		}
	case "e", "f4":
		if n := w.name(); n != "" && !w.bin && !w.file(n).Dir {
			return m.edit(w.user, path.Join(w.path, n))
		}
	case "o", "f9":
		if w.bin {
			return m.offer(m.t("In the bin", "Çöp kutusunda"), m.binActs())
		}
		return m.offer("", m.fileActs())
	default:
		if len(s) == 1 && s[0] >= '1' && s[0] <= '9' && int(s[0]-'1') < len(m.pages) {
			return m.goTo(int(s[0] - '1'))
		}
	}
	return nil
}

func (m *model) fileKeys() string {
	return m.t("tab other window   space choose   enter open   c copy   m move   d delete   n new   e edit   o more   f search   p places   b bin   . hidden   1-9 pages", "tab diğer pencere   boşluk seç   enter aç   c kopyala   m taşı   d sil   n yeni   e düzenle   o diğer   f ara   p yerler   b çöp   . gizli   1-9 sayfalar")
}

func (m *model) drawWindows(w, h int, warm, dim, chosen, bad lipgloss.Style) []string {
	each := (w - 3) / 2
	var both [2][]string
	for i := range both {
		both[i] = m.drawWindow(i, each, h, warm, dim, chosen, bad)
	}
	out := make([]string, 0, h)
	for y := range h {
		l := func(i int) string {
			if y < len(both[i]) {
				return both[i][y]
			}
			return ""
		}
		out = append(out, pad(l(0), each)+dim.Render(" │ ")+l(1))
	}
	return out
}

// ownerOf names the account of a window when there is more than one.
func (m *model) ownerOf(user int64) string {
	for _, p := range m.duo.places {
		if len(m.duo.places) > 1 && p.User == user {
			return p.Name + "  "
		}
	}
	return ""
}

func (m *model) drawWindow(i, wide, h int, warm, dim, chosen, bad lipgloss.Style) []string {
	w := &m.duo.w[i]
	on := i == m.duo.on
	title := m.ownerOf(w.user) + files.Look(w.path)
	if w.path == "." {
		title = m.ownerOf(w.user) + m.t("Home folder", "Ana klasör")
	}
	if w.bin {
		title = m.ownerOf(w.user) + m.t("Bin", "Çöp kutusu")
	}
	if on && (m.typing || m.filter != "") {
		title = "/ " + m.filter
		if m.typing {
			title += "▏"
		}
	}
	if n := ansi.StringWidth(title); n > wide-1 { // the end of a path says more than its beginning
		title = "…" + ansi.TruncateLeft(title, n-wide+2, "")
	}
	head := dim.Render(title)
	if on {
		head = warm.Render(title)
	}
	out := []string{"", head, dim.Render(strings.Repeat("─", wide))}
	if w.err != "" {
		for _, l := range strings.Split(ansi.Wordwrap(w.err, wide-2, ""), "\n") {
			out = append(out, bad.Render(l))
		}
		return out
	}
	names := m.names(i)
	long := wide >= 52 // there is room for the time
	name := wide - 13
	if long {
		name -= 18
	}
	room := h - len(out) - 2
	from := max(0, min(w.at-room/2, len(names)-room))
	var bytes int64
	for y := from; y < len(names) && y < from+room; y++ {
		n := names[y]
		mark, l := " ", ".."
		s, at, sick := "", "", false
		if g := slices.IndexFunc(w.gone, func(g files.Gone) bool { return g.ID == n }); w.bin && g >= 0 {
			if l, s, at = files.Look(w.gone[g].Name), size(w.gone[g].Size), when(w.gone[g].At); w.gone[g].Dir {
				l += "/"
			}
		} else if f := w.file(n); f.Name != "" {
			l, at = files.Look(n), when(f.At)
			switch {
			case f.Link:
				l, sick = l+" → "+files.Look(f.To), f.Lost
			case f.Dir:
				l += "/"
			default:
				s = size(f.Size)
			}
		}
		if w.marked[n] {
			mark = "✓"
		}
		t := mark + fit(l, name) + " " + strings.Repeat(" ", max(0, 9-len(s))) + s + " "
		if long {
			t += " " + pad(at, 16)
		}
		switch t = fit(t, wide); {
		case y == w.at && on:
			t = chosen.Render(t)
		case w.marked[n]:
			t = warm.Render(t)
		case sick:
			t = bad.Render(t)
		}
		out = append(out, t)
	}
	if len(names) == 0 || len(names) == 1 && names[0] == "" {
		empty := m.t("Nothing here yet.", "Henüz bir şey yok.")
		if m.loading {
			empty = "…"
		}
		out = append(out, dim.Render(" "+empty))
	}
	for n := range w.marked {
		bytes += w.file(n).Size
	}
	n := len(names)
	if n > 0 && names[0] == "" {
		n--
	}
	foot := strconv.Itoa(n) + m.t(" items", " öğe")
	if n := len(w.marked); n > 0 {
		foot += fmt.Sprintf(m.t(" · %d chosen · %s", " · %d seçili · %s"), n, size(bytes))
	}
	for len(out) < h-1 {
		out = append(out, "")
	}
	return append(out, dim.Render(" "+foot))
}
