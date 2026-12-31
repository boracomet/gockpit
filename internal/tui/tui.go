// Package tui shows the panel in a terminal. It asks the same addresses as the pages and offers the same actions.
package tui

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
)

// A row is one thing of a section. Enter shows what can be done with it.
type row struct {
	cells []string
	bad   bool
	note  string // shown below the list while the row is chosen
	acts  []action
}

// An action asks for its fields first, when it has some.
type action struct {
	title  core.Text
	ask    core.Text // a question before something that cannot be undone
	fields []field
	do     func(ctx context.Context, v map[string]string) (api.Done, error)
	here   func(v map[string]string) tea.Cmd  // instead of do, for what only changes the view
	exists bool                               // when a name is taken, ask what to do with it
	or     []action                           // what else can be done when it does not work
	run    []string                           // a command of this program that takes the whole screen, instead of do
	line   func(v map[string]string) []string // the same, made from the fields
	told   bool                               // what comes back is only to read, nothing to keep
}

// A field is one line of a form. With options it is a choice.
type field struct {
	key     string
	label   core.Text
	hint    core.Text
	value   string
	options []option
	secret  bool
}

type option struct{ value, title string }

type section struct {
	title core.Text
	empty core.Text
	load  func(ctx context.Context, c *api.Client) ([]string, []row, []action, error) // heads, rows and what can be made new
	every time.Duration
	files bool // two windows with files instead of a list
}

type (
	loaded struct {
		page  int
		heads []string
		rows  []row
		news  []action
		err   error
	}
	acted struct {
		done api.Done
		err  error
	}
	line  string
	ended struct{ err error }
	turn  int
	step  api.Task
)

type model struct {
	ctx      context.Context
	c        *api.Client
	pages    []section
	page     int
	heads    []string
	rows     []row
	news     []action
	at       int
	w, h     int
	loading  bool
	err      string
	filter   string
	typing   bool
	dark     bool
	menu     []action // open when not nil
	pick     int
	form     *action
	inputs   []input
	focus    int
	sure     bool // the question of an action is open
	values   map[string]string
	busy     bool
	log      []string // open when not nil
	logEnd   bool
	lines    chan tea.Msg
	message  string
	bad      bool
	show     []string
	showOpen bool
	told     bool
	round    int
	duo      windows
	head     string // of the menu, when it is not the row
	reading  *read  // a text that is open
	readAt   int
	work     int64 // the task whose log is open
	how      api.Task
	drafts   []*api.Draft // texts that were with an editor
}

type input struct {
	field
	text []rune
	at   int
	pick int
}

func (in *input) get() string {
	if len(in.options) > 0 {
		return in.options[in.pick].value
	}
	return strings.TrimSpace(string(in.text))
}

// Run shows the panel until the person leaves.
func Run(ctx context.Context, c *api.Client, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModel(ctx, c)
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	for _, d := range m.drafts {
		d.Close()
	}
	if err != nil && ctx.Err() != nil {
		return nil
	}
	return err
}

func newModel(ctx context.Context, c *api.Client) *model {
	m := &model{ctx: ctx, c: c, pages: sections(), lines: make(chan tea.Msg, 64), dark: true, duo: newWindows()}
	c.Step = func(t api.Task) { m.tell(step(t)) }
	return m
}

// tell hands on what happens in the background, unless the program is over.
func (m *model) tell(msg tea.Msg) {
	select {
	case m.lines <- msg:
	case <-m.ctx.Done():
	}
}

func (m *model) t(en, tr string) string { return core.T(en, tr).In(m.c.Locale) }

func (m *model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, m.load(), m.wait()) }

func (m *model) load() tea.Cmd {
	page, s := m.page, m.pages[m.page]
	if s.files {
		return m.fillBoth()
	}
	m.loading = true
	return func() tea.Msg {
		heads, rows, news, err := s.load(m.ctx, m.c)
		return loaded{page, heads, rows, news, err}
	}
}

func (m *model) wait() tea.Cmd { return func() tea.Msg { return <-m.lines } }

func (m *model) again() tea.Cmd {
	m.round++
	n, d := m.round, m.pages[m.page].every
	if d == 0 {
		d = 15 * time.Second
	}
	return tea.Tick(d, func(time.Time) tea.Msg { return turn(n) })
}

func (m *model) seen() []row {
	if m.filter == "" {
		return m.rows
	}
	return slices.DeleteFunc(slices.Clone(m.rows), func(r row) bool {
		return !strings.Contains(strings.ToLower(strings.Join(r.cells, " ")), strings.ToLower(m.filter))
	})
}

func (m *model) goTo(p int) tea.Cmd {
	m.page, m.at, m.filter, m.rows, m.heads, m.news, m.err, m.message = (p+len(m.pages))%len(m.pages), 0, "", nil, nil, nil, "", ""
	return m.load()
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case loaded:
		if msg.page != m.page {
			return m, nil
		}
		m.loading, m.err = false, ""
		if msg.err != nil {
			m.err = core.AsError(msg.err).Msg.In(m.c.Locale)
		} else {
			m.heads, m.rows, m.news = msg.heads, msg.rows, msg.news
		}
		m.at = max(0, min(m.at, len(m.seen())-1))
		return m, m.again()
	case filled:
		return m, m.filled(msg)
	case placed:
		if m.duo.places = msg.all; msg.open {
			m.busy = false
			return m, m.offer(m.t("Where to", "Nereye"), m.placeActs())
		}
	case read:
		if m.busy = false; msg.err != nil {
			m.say(msg.err)
			return m, nil
		}
		m.reading, m.readAt = &msg, 0
	case found:
		m.found(msg)
	case drafted:
		return m, m.drafted(msg)
	case written:
		return m, m.written(msg)
	case step:
		m.how = api.Task(msg)
		return m, m.wait()
	case turn:
		if int(msg) == m.round {
			return m, m.load()
		}
	case acted:
		return m, m.finished(msg)
	case line:
		m.log = append(m.log, strings.Split(strings.TrimRight(string(msg), "\n"), "\n")...)
		return m, m.wait()
	case ended:
		m.logEnd = true
		if msg.err != nil {
			m.log = append(m.log, "▲ "+core.AsError(msg.err).Msg.In(m.c.Locale))
		} else {
			m.log = append(m.log, "● "+m.t("Done.", "Tamam."))
		}
		return m, tea.Batch(m.wait(), m.load())
	case tea.PasteMsg:
		if in := m.input(); in != nil && len(in.options) == 0 {
			in.insert([]rune(strings.NewReplacer("\r", "", "\n", " ").Replace(msg.Content)))
		}
	case tea.MouseWheelMsg:
		if m.here() && m.menu == nil && m.form == nil && m.log == nil {
			return m, m.key(tea.KeyPressMsg{Code: map[bool]rune{true: tea.KeyUp, false: tea.KeyDown}[msg.Mouse().Button == tea.MouseWheelUp]})
		}
		if msg.Mouse().Button == tea.MouseWheelUp {
			m.at = max(0, m.at-3)
		} else {
			m.at = max(0, min(len(m.seen())-1, m.at+3))
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) finished(a acted) tea.Cmd {
	m.busy, m.sure = false, false
	if a.err != nil {
		e := core.AsError(a.err)
		m.message, m.bad = e.Msg.In(m.c.Locale), true
		if m.form != nil {
			if i := slices.IndexFunc(m.inputs, func(in input) bool { return in.key == e.Field }); i >= 0 {
				m.focus = i
			}
		}
		if m.form != nil && (m.form.exists && e.Code == "exists" || len(m.form.or) > 0) {
			m.form.or = m.instead(*m.form)
			head := m.message
			acts := m.form.or
			m.form = nil
			return m.offer(head, acts)
		}
		if m.form != nil && len(m.inputs) == 0 {
			m.form, m.menu = nil, nil
		}
		return nil
	}
	m.told = m.form != nil && m.form.told
	m.form, m.menu, m.message, m.bad = nil, nil, a.done.Message, false
	m.win().marked = map[string]bool{}
	if len(a.done.Show) > 0 {
		m.show = nil
		for _, s := range a.done.Show {
			if s.Image == "" { // a terminal shows the text it stands for
				m.show = append(m.show, s.Name, s.Value+s.Link)
			}
		}
		m.showOpen = true
	}
	if id := a.done.Task; id != 0 {
		m.follow(id)
	}
	return m.load()
}

// instead are the ways out when something is in the way.
func (m *model) instead(a action) []action {
	if !a.exists {
		return a.or
	}
	was := map[string]string{}
	for i := range m.inputs {
		was[m.inputs[i].key] = m.inputs[i].get()
	}
	out := []action{}
	for _, c := range []struct {
		how   string
		title core.Text
	}{{"both", core.T("Keep both", "İkisini de tut")}, {"replace", core.T("Replace", "Değiştir")}, {"skip", core.T("Skip what is there", "Var olanları atla")}} {
		out = append(out, action{title: c.title, do: func(ctx context.Context, _ map[string]string) (api.Done, error) {
			v := maps.Clone(was)
			v["exists"] = c.how
			return a.do(ctx, v)
		}})
	}
	return out
}

// follow opens the log of work in the background.
func (m *model) follow(id int64) {
	m.log, m.logEnd, m.work, m.how = []string{}, false, id, api.Task{}
	go func() {
		err := m.c.Watch(m.ctx, id, func(s string) { m.tell(line(s)) })
		m.tell(ended{err})
	}()
}

func (m *model) input() *input {
	if m.form == nil || m.sure || len(m.inputs) == 0 || m.focus >= len(m.inputs) {
		return nil
	}
	return &m.inputs[m.focus]
}

func (in *input) insert(r []rune) {
	in.text = slices.Insert(in.text, in.at, r...)
	in.at += len(r)
}

// whole gives the screen to a command of this program.
func (m *model) whole(line []string) tea.Cmd {
	program, err := os.Executable()
	if err != nil {
		program = brand.Bin
	}
	x := exec.CommandContext(m.ctx, program, append(slices.Clone(line), "--"+m.c.Locale)...)
	return tea.ExecProcess(x, func(err error) tea.Msg { return acted{err: err} })
}

func (m *model) open(a action) tea.Cmd {
	m.message = ""
	if a.run != nil {
		m.menu = nil
		return m.whole(a.run)
	}
	m.form, m.inputs, m.focus, m.sure = &a, nil, 0, false
	for _, f := range a.fields {
		in := input{field: f, text: []rune(f.value), at: len([]rune(f.value))}
		if i := slices.IndexFunc(f.options, func(o option) bool { return o.value == f.value }); i > 0 {
			in.pick = i
		}
		m.inputs = append(m.inputs, in)
	}
	if len(a.fields) == 0 {
		return m.send()
	}
	return nil
}

// send asks when the action wants that and then does it.
func (m *model) send() tea.Cmd {
	if m.form.ask.EN != "" && !m.sure {
		m.sure = true
		return nil
	}
	v := map[string]string{}
	for i := range m.inputs {
		v[m.inputs[i].key] = m.inputs[i].get()
	}
	if f := m.form.here; f != nil {
		m.form, m.menu, m.sure = nil, nil, false
		return f(v)
	}
	if line := m.form.line; line != nil {
		m.form = nil
		return m.whole(line(v))
	}
	m.busy, m.message = true, ""
	do := m.form.do
	return func() tea.Msg {
		d, err := do(m.ctx, v)
		return acted{d, err}
	}
}

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	if s == "ctrl+c" {
		return tea.Quit
	}
	switch {
	case m.busy:
		return nil
	case m.showOpen:
		if s == "enter" || s == "esc" {
			m.showOpen = false
		}
		return nil
	case m.sure:
		switch s {
		case "y", "e", "enter":
			return m.send()
		case "n", "h", "esc":
			m.sure = false
			if len(m.inputs) == 0 {
				m.form = nil
			}
		}
		return nil
	case m.form != nil:
		return m.formKey(k, s)
	case m.reading != nil:
		page := max(1, m.h-9)
		switch s {
		case "esc", "q", "enter", "left", "v", "f3":
			m.reading = nil
			return nil
		case "up", "k":
			m.readAt--
		case "down", "j":
			m.readAt++
		case "pgup":
			m.readAt -= page
		case "pgdown", "space":
			m.readAt += page
		case "home", "g":
			m.readAt = 0
		case "end", "G":
			m.readAt = len(m.reading.lines)
		}
		m.readAt = max(0, min(m.readAt, len(m.reading.lines)-page))
		return nil
	case m.log != nil:
		if s == "s" && m.how.State == "running" && !m.logEnd {
			id := m.work
			return func() tea.Msg {
				if _, err := m.c.Post(m.ctx, "/tasks/"+itoa(id)+"/stop", nil); err != nil {
					return acted{err: err}
				}
				return nil
			}
		}
		if s == "esc" || s == "enter" || s == "q" {
			m.log, m.message = nil, "" // the work itself goes on
		}
		return nil
	case m.menu != nil:
		switch s {
		case "esc", "left", "q":
			m.menu = nil
		case "up", "k":
			m.pick = (m.pick + len(m.menu) - 1) % len(m.menu)
		case "down", "j":
			m.pick = (m.pick + 1) % len(m.menu)
		case "pgup":
			m.pick = max(0, m.pick-10)
		case "pgdown":
			m.pick = min(len(m.menu)-1, m.pick+10)
		case "enter", "right":
			return m.open(m.menu[m.pick])
		}
		return nil
	case m.typing:
		switch s {
		case "enter":
			m.typing = false
		case "esc":
			m.typing, m.filter = false, ""
		case "backspace":
			if r := []rune(m.filter); len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		default:
			m.filter += k.Text
		}
		m.at = 0
		if m.here() {
			m.names(m.duo.on)
			m.win().at = 0
		}
		return nil
	}
	if m.here() {
		return m.fileKey(s)
	}
	n := len(m.seen())
	switch s {
	case "q":
		return tea.Quit
	case "esc":
		m.filter, m.message = "", ""
	case "up", "k":
		m.at = max(0, m.at-1)
	case "down", "j":
		m.at = max(0, min(n-1, m.at+1))
	case "pgup":
		m.at = max(0, m.at-10)
	case "pgdown":
		m.at = max(0, min(n-1, m.at+10))
	case "home", "g":
		m.at = 0
	case "end", "G":
		m.at = max(0, n-1)
	case "tab", "right", "l":
		return m.goTo(m.page + 1)
	case "shift+tab", "left", "h":
		return m.goTo(m.page - 1)
	case "/":
		m.typing, m.filter = true, ""
	case "r":
		return m.load()
	case "n", "+":
		if len(m.news) == 1 {
			return m.open(m.news[0])
		} else if len(m.news) > 1 {
			m.menu, m.pick, m.head = m.news, 0, ""
		}
	case "enter":
		if m.at < n && len(m.seen()[m.at].acts) > 0 {
			m.menu, m.pick, m.head, m.message = m.seen()[m.at].acts, 0, "", ""
		}
	default:
		if len(s) == 1 && s[0] >= '1' && s[0] <= '9' && int(s[0]-'1') < len(m.pages) {
			return m.goTo(int(s[0] - '1'))
		}
	}
	return nil
}

func (m *model) formKey(k tea.KeyPressMsg, s string) tea.Cmd {
	in := m.input()
	switch s {
	case "esc":
		m.form, m.message = nil, ""
		return nil
	case "enter":
		if m.focus < len(m.inputs)-1 {
			m.focus++
			return nil
		}
		return m.send()
	case "ctrl+s":
		return m.send()
	case "tab", "down":
		m.focus = (m.focus + 1) % len(m.inputs)
		return nil
	case "shift+tab", "up":
		m.focus = (m.focus + len(m.inputs) - 1) % len(m.inputs)
		return nil
	}
	if in == nil {
		return nil
	}
	if o := len(in.options); o > 0 {
		switch s {
		case "left":
			in.pick = (in.pick + o - 1) % o
		case "right", "space":
			in.pick = (in.pick + 1) % o
		}
		return nil
	}
	switch s {
	case "left":
		in.at = max(0, in.at-1)
	case "right":
		in.at = min(len(in.text), in.at+1)
	case "home", "ctrl+a":
		in.at = 0
	case "end", "ctrl+e":
		in.at = len(in.text)
	case "ctrl+u":
		in.text, in.at = nil, 0
	case "backspace":
		if in.at > 0 {
			in.text = slices.Delete(in.text, in.at-1, in.at)
			in.at--
		}
	case "delete":
		if in.at < len(in.text) {
			in.text = slices.Delete(in.text, in.at, in.at+1)
		}
	default:
		if k.Text != "" {
			in.insert([]rune(k.Text))
		}
	}
	return nil
}

func (m *model) View() tea.View {
	v := tea.NewView(m.draw())
	v.AltScreen, v.WindowTitle, v.MouseMode = true, brand.Name, tea.MouseModeCellMotion
	return v
}

const side = 22

func (m *model) draw() string {
	if m.w < 60 || m.h < 14 {
		return m.t("This window is too small.", "Bu pencere çok küçük.")
	}
	pick := lipgloss.LightDark(m.dark)
	c := func(light, dark string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(pick(lipgloss.Color(light), lipgloss.Color(dark)))
	}
	dim, warm := c("#59626d", "#abb3be"), c("#97501a", "#f3bd8c").Bold(true)
	chosen := c("#ffffff", "#18222f").Background(pick(lipgloss.Color("#3a6ea5"), lipgloss.Color("#9cc0ec")))
	good, bad := c("#2f8159", "#86d1a8"), c("#b23c26", "#ff9f8b")
	left := []string{"", " " + warm.Render(brand.Name), ""}
	for i, p := range m.pages {
		t := fmt.Sprintf(" %d  %s", i+1, p.title.In(m.c.Locale))
		if i > 8 {
			t = "    " + p.title.In(m.c.Locale)
		}
		if t = fit(t, side-2); i == m.page {
			t = warm.Render(t)
		}
		left = append(left, t)
	}
	side := side
	if m.here() && m.w < 110 {
		side = 0 // two windows need the room
	}
	w, h := m.w-side-3, m.h-3
	var body []string
	switch {
	case m.showOpen:
		body = m.secrets(w, warm, dim)
	case m.sure:
		body = append(body, "", warm.Render(m.form.title.In(m.c.Locale)), "")
		body = append(body, strings.Split(ansi.Wordwrap(m.form.ask.In(m.c.Locale), w, ""), "\n")...)
		body = append(body, "", m.t("y  yes      n  no", "e  evet     h  hayır"))
	case m.form != nil:
		body = m.drawForm(w, h, warm, dim, chosen)
	case m.reading != nil:
		body = append(body, "", warm.Render(m.reading.title), "")
		for _, l := range m.reading.lines[min(m.readAt, len(m.reading.lines)):min(m.readAt+max(1, h-4), len(m.reading.lines))] {
			body = append(body, files.Look(strings.ReplaceAll(strings.TrimSuffix(l, "\r"), "\t", "    ")))
		}
	case m.log != nil:
		body = append(body, "", warm.Render(m.t("At work", "Çalışıyor")), "")
		if m.logEnd {
			body[1] = warm.Render(m.t("Finished", "Bitti"))
		}
		var out []string
		if t := m.how; !m.logEnd && t.All > 0 {
			n := int(min(30*t.Done/t.All, 30))
			body = append(body, warm.Render(strings.Repeat("█", n))+dim.Render(strings.Repeat("░", 30-n))+fmt.Sprintf(" %d %%  ", min(100*t.Done/t.All, 100))+files.Look(t.What), "")
		}
		for _, l := range m.log {
			out = append(out, strings.Split(ansi.Hardwrap(ansi.Strip(l), w, true), "\n")...)
		}
		body = append(body, out[max(0, len(out)-(h-len(body)-1)):]...)
	case m.menu != nil:
		title := m.t("New", "Yeni")
		if r := m.seen(); m.head != "" {
			title = m.head
		} else if m.here() {
			if title = files.Look(m.win().name()); len(m.win().marked) > 1 {
				title = fmt.Sprintf(m.t("%d things", "%d öğe"), len(m.win().marked))
			}
		} else if m.at < len(r) && len(r[m.at].acts) > 0 && len(m.menu) == len(r[m.at].acts) {
			title = r[m.at].cells[0]
		}
		body = append(body, "", warm.Render(title), "")
		wide := 44
		for _, a := range m.menu {
			wide = max(wide, ansi.StringWidth(a.title.In(m.c.Locale))+4)
		}
		room := h - len(body)
		from := max(0, min(m.pick-room/2, len(m.menu)-room))
		for i := from; i < len(m.menu) && i < from+room; i++ {
			t := fit("  "+m.menu[i].title.In(m.c.Locale), min(w, wide))
			if i == m.pick {
				t = chosen.Render(t)
			}
			body = append(body, t)
		}
	case m.here():
		body = m.drawWindows(w, h, warm, dim, chosen, bad)
	default:
		body = m.drawList(w, h, warm, dim, chosen, bad)
	}
	var b strings.Builder
	for i := range h {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(body) {
			r = body[i]
		}
		if side > 0 {
			b.WriteString(pad(l, side) + dim.Render("│") + " ")
		}
		b.WriteString(ansi.Truncate(r, w, "…") + "\n")
	}
	msg := ""
	if m.busy {
		msg = m.t("One moment…", "Bir saniye…")
	} else if m.message != "" {
		msg = good.Render("● " + m.message)
		if m.bad {
			msg = bad.Render("▲ " + m.message)
		}
	}
	b.WriteString(" " + ansi.Truncate(msg, m.w-2, "…") + "\n")
	b.WriteString(dim.Render(" " + ansi.Truncate(m.keys(), m.w-2, "…")))
	return b.String()
}

func (m *model) keys() string {
	switch {
	case m.showOpen:
		return m.t("enter close", "enter kapat")
	case m.sure:
		return ""
	case m.form != nil:
		return m.t("tab next field   ←→ choose   enter next, send at the end   esc back", "tab sonraki alan   ←→ seç   enter ilerle, sonda gönder   esc geri")
	case m.reading != nil:
		return m.t("↑↓ move   space next page   esc back", "↑↓ ilerle   boşluk sonraki sayfa   esc geri")
	case m.log != nil:
		return m.t("esc close, the work goes on   s stop it, when that is possible", "esc kapat, iş sürer   s durdur, mümkünse")
	case m.menu != nil:
		return m.t("↑↓ choose   enter do it   esc back", "↑↓ seç   enter yap   esc geri")
	case m.typing:
		return m.t("type to search   enter keep   esc clear", "aramak için yazın   enter tamam   esc temizle")
	}
	if m.here() {
		return m.fileKeys()
	}
	s := m.t("↑↓ choose   enter actions   tab next page   / search", "↑↓ seç   enter eylemler   tab sonraki sayfa   / ara")
	if len(m.news) > 0 {
		s += m.t("   n new", "   n yeni")
	}
	return s + m.t("   q quit", "   q çık")
}

func (m *model) secrets(w int, bold, dim lipgloss.Style) []string {
	out := []string{"", bold.Render(m.t("Copy this now", "Bunları şimdi kopyalayın")), ""}
	if m.told {
		out = out[:1]
	}
	for i := 0; i+1 < len(m.show); i += 2 {
		for l := range strings.SplitSeq(ansi.Wordwrap(m.show[i], max(30, w), ""), "\n") {
			out = append(out, dim.Render(l))
		}
		if m.told {
			out = append(out, strings.Split(ansi.Wordwrap("  "+m.show[i+1], w, ""), "\n")...)
			continue
		}
		out = append(out, strings.Split(m.show[i+1], "\n")...)
		out = append(out, "")
	}
	return out
}

func (m *model) drawList(w, h int, bold, dim, chosen, bad lipgloss.Style) []string {
	title := m.pages[m.page].title.In(m.c.Locale)
	if m.typing || m.filter != "" {
		title += "  / " + m.filter
		if m.typing {
			title += "▏"
		}
	}
	out := []string{"", bold.Render(title), ""}
	rows := m.seen()
	switch {
	case m.err != "":
		return append(out, bad.Render("▲ "+m.err))
	case m.rows == nil && m.loading:
		return append(out, dim.Render("…"))
	case len(rows) == 0 && m.filter != "":
		return append(out, dim.Render(m.t("Nothing found.", "Bulunamadı.")))
	case len(rows) == 0:
		return append(out, dim.Render(m.pages[m.page].empty.In(m.c.Locale)))
	}
	wide := make([]int, 0, 8)
	grow := func(cells []string) {
		for i, c := range cells {
			if i == len(wide) {
				wide = append(wide, 0)
			}
			wide[i] = min(max(wide[i], ansi.StringWidth(c)), 42)
		}
	}
	grow(m.heads)
	for _, r := range rows {
		grow(r.cells)
	}
	put := func(cells []string) string {
		var b strings.Builder
		b.WriteString(" ")
		for i, c := range cells {
			b.WriteString(pad(ansi.Truncate(c, wide[i], "…"), wide[i]+3))
		}
		return b.String()
	}
	if len(m.heads) > 0 {
		out = append(out, dim.Render(put(m.heads)))
	}
	room := h - len(out) - 3
	from := max(0, min(m.at-room/2, len(rows)-room))
	for i := from; i < len(rows) && i < from+room; i++ {
		l := fit(put(rows[i].cells), w)
		if i == m.at {
			l = chosen.Render(l)
		} else if rows[i].bad {
			l = bad.Render(l)
		}
		out = append(out, l)
	}
	if m.at < len(rows) && rows[m.at].note != "" {
		out = append(out, "", dim.Render(ansi.Truncate(rows[m.at].note, w, "…")))
	}
	return out
}

func (m *model) drawForm(w, h int, bold, dim, chosen lipgloss.Style) []string {
	out, end := []string{"", bold.Render(m.form.title.In(m.c.Locale)), ""}, 0
	for i := range m.inputs {
		in := &m.inputs[i]
		here := i == m.focus
		mark := "  "
		if here {
			mark = "› "
		}
		out = append(out, mark+in.label.In(m.c.Locale))
		var v string
		if len(in.options) > 0 {
			v = "‹ " + in.options[in.pick].title + " ›"
			if here {
				v = chosen.Render(v)
			}
		} else {
			t := in.text
			if in.secret {
				t = []rune(strings.Repeat("•", len(t)))
			}
			if here {
				at := " "
				rest := ""
				if in.at < len(t) {
					at, rest = string(t[in.at]), string(t[in.at+1:])
				}
				v = string(t[max(0, in.at-(w-8)):in.at]) + chosen.Render(at) + rest
			} else if len(t) == 0 {
				v = dim.Render("-")
			} else {
				v = string(t)
			}
		}
		out = append(out, "    "+v)
		if here && in.hint.EN != "" {
			for l := range strings.SplitSeq(ansi.Wordwrap(in.hint.In(m.c.Locale), w-6, ""), "\n") {
				out = append(out, "    "+dim.Render(l))
			}
		}
		if here {
			end = len(out)
		}
	}
	return out[max(0, end-h):] // a long form moves along
}

func pad(s string, w int) string {
	if n := w - ansi.StringWidth(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

func fit(s string, w int) string { return pad(ansi.Truncate(s, w, "…"), w) }
