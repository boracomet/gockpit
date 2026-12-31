// The editor: several files at once, each with its own history. codemirror.js brings the part one writes in.
if (typeof codeEditor !== "undefined") {
const ed = $("#ed"), first = Object.fromEntries(new FormData($("form", ed))), W = JSON.parse(ed.dataset.words), user = +ed.dataset.user, lang = document.documentElement.lang
const say = (k, ...v) => W[k].replace(/%s/g, () => v.shift())
const icon = n => $(`[data-i="${n}"]`, $("#icons").content).firstElementChild.cloneNode(true)
const base = p => p.slice(p.lastIndexOf("/") + 1), parent = p => p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "."
const query = o => new URLSearchParams(o)
const look = s => s.replace(/[\u{10fe00}-\u{10feff}\x80-\x9f\u200b-\u200f\u2028-\u202e\u2060-\u206f\ufeff]/gu, "\ufffd")
const post = (op, body) => call(`/files/${op}?user=${user}`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) })
const complain = e => { if (e instanceof Error) throw e; toast(e.text) }
const press = (i, text, run) => { const b = el("button", null, "bare icon-only"); b.type = "button"; b.title = b.ariaLabel = text; b.append(icon(i)); b.onclick = run; return b }
const sets = ed.dataset.sets.split(",").map(s => s.split("|"))
let likes = { wrap: false, check: true, files: true }
try { Object.assign(likes, JSON.parse(localStorage.getItem("editor") ?? "{}")) } catch {}
const like = (k, v) => { likes[k] = v; try { localStorage.setItem("editor", JSON.stringify(likes)) } catch {} }

// choose asks and gives the answer, or null.
function choose(title, text, answers) {
	return new Promise(done => {
		const d = el("dialog"), b = el("div", null, "body"), acts = el("div", null, "acts")
		let answer = null
		const add = (label, v, cls) => { const x = el("button", label, cls); x.type = "button"; x.onclick = () => { answer = v; d.close() }; acts.append(x); return x }
		add(W.cancel, null)
		const last = answers.map(([v, label], i) => add(label, v, i === answers.length - 1 ? "main" : "")).at(-1)
		b.append(el("h2", title), el("p", text), acts)
		d.append(b)
		d.onclose = () => { d.remove(); done(answer); view.focus() }
		document.body.append(d)
		d.showModal()
		last.focus()
	})
}

// The parts of the page
const box = el("div", null, "ed"), side = el("aside"), right = el("div", null, "ed-side"), bar = el("div", null, "ed-bar"), tabs = el("div", null, "ed-tabs"), room = el("div", null, "ed-text"), foot = el("div", null, "ed-foot"), alert = el("div", null, "note")
const where = el("span"), at = el("span"), how = el("span"), save = el("button", W.save, "main")
save.type = "button"
save.title = (/Mac|iPhone|iPad/.test(navigator.platform) ? "⌘" : "Ctrl+") + "S"
save.onclick = () => store(now)
tabs.role = "tablist"
tabs.ariaLabel = W.open_files
bar.role = "toolbar"
at.ariaLive = "off"
alert.hidden = true
const gap = el("span", null, "end")
bar.append(press("list", W.files, () => { if (matchMedia("(max-width: 860px)").matches) return box.classList.toggle("with-files"); like("files", !likes.files); box.classList.toggle("alone", !likes.files) }), save, press("rise", W.undo, () => view.undo()), press("refresh", W.redo, () => view.redo()), press("search", W.find, () => view.find()), press("text", W.line, line), gap, press("sliders", W.settings, settings))
$("svg", bar.children[2]).style.rotate = "-90deg"
foot.append(where, at, how)
right.append(bar, tabs, alert, room, foot)
box.append(side, right)
box.classList.toggle("alone", !likes.files)

// The part one writes in stands in a shadow root: only there it may bring its own styles.
const shade = room.attachShadow({ mode: "open" }), inner = document.createElement("div")
const own = new CSSStyleSheet()
own.replaceSync(":host { display: block } div { box-sizing: border-box } :host > div { height: 100% }")
shade.adoptedStyleSheets = [own]
shade.append(inner)
first.text = $("textarea", ed).value
ed.replaceChildren(box)
const view = codeEditor.make({ root: shade, parent: inner, words: JSON.parse(ed.dataset.editor), wrap: likes.wrap, changed: edited })

// The files that are open
const open_ = []
let now = null
function edited(changed) {
	if (!now) return
	const [l, c] = view.at()
	at.textContent = say("at", l, c)
	if (!changed) return
	const was = now.dirty
	now.dirty = view.text() !== now.text
	if (was !== now.dirty) mark()
}
function mark() {
	tabs.replaceChildren(...open_.map(f => {
		const s = el("span"), b = el("button", look(base(f.path)) + (f.dirty ? " " : "")), x = press("x", say("close_file", look(base(f.path))), () => shut(f))
		b.type = "button"
		b.role = "tab"
		b.title = look(f.path) + (f.dirty ? " · " + W.not_saved : "")
		b.ariaSelected = String(f === now)
		b.tabIndex = f === now ? 0 : -1
		b.classList.toggle("dirty", !!f.dirty)
		b.onclick = () => turn(f)
		b.onauxclick = e => { if (e.button === 1) shut(f) }
		b.onkeydown = e => { const n = { ArrowRight: 1, ArrowLeft: -1 }[e.key]; if (n) { turn(open_.at((open_.indexOf(f) + n) % open_.length)); $("[aria-selected=true]", tabs).focus() } else if (e.key === "Delete") shut(f) }
		s.append(b, x)
		return s
	}))
	save.disabled = !now?.dirty
	document.title = (now?.dirty ? "● " : "") + look(base(now.path)) + title
	where.textContent = look(now.path)
	how.textContent = `${sets.find(s => s[0] === now.charset)?.[1] ?? now.charset} · ${now.lines ? W.lines_dos : W.lines_unix}`
	$$("a", side).forEach(a => a.dataset.to === now.path ? a.ariaCurrent = "true" : a.removeAttribute("aria-current"))
	history.replaceState(null, "", "/files/edit?" + [["user", user], ["path", now.path], ...open_.filter(f => f !== now).map(f => ["path", f.path])].map(x => x.map(encodeURIComponent).join("=")).join("&"))
}
const title = document.title.slice(document.title.lastIndexOf(" · "))
function turn(f, focus = true) {
	if (now) now.state = view.keep()
	now = f
	view.show(f.state)
	alert.hidden = true
	mark()
	edited(false)
	$("[aria-selected=true]", tabs)?.scrollIntoView({ block: "nearest", inline: "nearest" })
	if (focus) view.focus()
	look_(f)
}
function take(d) {
	const f = { path: d.path, text: d.text, mark: d.mark, charset: d.charset, lines: d.lines, state: null, dirty: false }
	f.state = view.file(d.text, base(d.path), look(d.path))
	return f
}
async function load(path) {
	const there = open_.find(f => f.path === path)
	if (there) return turn(there)
	try {
		const f = take(await call("/files/edit?" + query({ user, path })))
		open_.push(f)
		turn(f)
	} catch (e) { complain(e) }
	box.classList.remove("with-files")
}
// again reads a file once more, perhaps with another character set.
async function again(f, charset) {
	const d = await call("/files/edit?" + query({ user, path: f.path, ...(charset ? { charset } : {}) }))
	Object.assign(f, take(d))
	if (f === now) { now = null; turn(f) }
}
async function shut(f) {
	if (f.dirty && !await choose(say("unsaved", look(base(f.path))), W.unsaved_text, [["yes", W.lose]])) return
	const i = open_.indexOf(f)
	open_.splice(i, 1)
	if (!open_.length) { now = null; return void (location.href = "/files?" + query({ user, path: parent(f.path), show: base(f.path) })) }
	if (f === now) { now = null; turn(open_[Math.min(i, open_.length - 1)]) } else mark()
}

let storing = false
async function store(f, more = {}) {
	if (!f || storing) return
	const text = f === now ? view.text() : f.state.doc.toString(), name = look(base(f.path))
	storing = true
	save.disabled = true
	let next
	try {
		const d = (await post("write", { path: f.path, text, mark: f.mark, charset: f.charset, lines: f.lines || undefined, check: likes.check, ...more })).data
		Object.assign(f, { text, mark: d.mark })
		f.dirty = (f === now ? view.text() : text) !== text
		alert.hidden = true
		toast(W.saved)
	} catch (e) {
		if (e instanceof Error) throw e
		if (e.code === "changed") {
			const a = await choose(say("changed", name), e.text, [["theirs", W.theirs], ["mine", W.mine]])
			if (a === "mine") next = { ...more, mark: "" }
			else if (a) await again(f).catch(complain)
		} else if (e.code === "grammar") {
			const a = await choose(W.mistake, e.text, [["yes", W.anyway], ["go", W.to_mistake]])
			if (a === "yes") next = { ...more, check: false }
			else if (a) view.go(+(/\d+/.exec(e.text)?.[0] ?? 1))
		} else toast(e.text)
	} finally { storing = false; if (now) mark() }
	if (next) return store(f, next)
}

// look_ tells when a file is not the one that was opened any more.
async function look_(f) {
	const d = await call("/files/edit?" + query({ user, path: f.path, charset: f.charset })).catch(() => null)
	if (!d || f !== now || d.mark === f.mark || storing) return
	if (!f.dirty) return void again(f, f.charset).catch(() => {})
	const b = el("button", W.theirs)
	b.type = "button"
	b.onclick = () => again(f).catch(complain)
	alert.replaceChildren(icon("alert"), el("p", say("changed", look(base(f.path))) + ". " + W.changed_text), b)
	alert.hidden = false
}
addEventListener("focus", () => { if (now) look_(now) })
addEventListener("beforeunload", e => { if (open_.some(f => f.dirty)) e.preventDefault() })
document.addEventListener("keydown", e => {
	if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "s") return
	e.preventDefault()
	if (now?.dirty && !$("dialog[open]")) store(now)
}, true)

// A small window with fields. It gives what was written, or null.
function form(title, parts, yes) {
	return new Promise(done => {
		const d = el("dialog"), f = el("form"), acts = el("div", null, "acts"), no = el("button", W.cancel), ok = el("button", yes, "main")
		let answer = null
		no.type = "button"
		no.onclick = () => d.close()
		acts.append(no, ok)
		f.append(el("h2", title), ...parts, acts)
		f.onsubmit = e => { e.preventDefault(); answer = new FormData(f); d.close() }
		d.append(f)
		d.onclose = () => { d.remove(); done(answer); view.focus() }
		document.body.append(d)
		d.showModal()
	})
}
function part(label, input, hint) {
	const p = el("div", null, "field"), l = el("label", label)
	l.htmlFor = input.id = "x-" + input.name
	p.append(l, input)
	if (hint) p.append(el("small", hint))
	return p
}
function tick(name, label, on, hint) {
	const l = el("label", null, "check"), i = el("input"), s = el("span")
	Object.assign(i, { type: "checkbox", name, checked: on })
	s.append(el("b", label))
	if (hint) s.append(el("small", hint))
	l.append(i, s)
	return l
}
function list(name, all, value) {
	const s = el("select")
	s.name = name
	for (const [v, text] of all) { const o = el("option", text); o.value = v; s.append(o) }
	s.value = value
	return s
}
async function line() {
	const i = el("input")
	Object.assign(i, { name: "line", type: "number", min: 1, required: true, value: view.at()[0] })
	const d = await form(W.line, [part(W.which_line, i)], W.go)
	if (d) view.go(+d.get("line"))
}
async function settings() {
	const f = now, d = await form(W.settings, [tick("wrap", W.wrap, likes.wrap), tick("check", W.check, likes.check, W.check_hint), part(W.charset, list("charset", sets, f.charset)), part(W.lines, list("lines", [["", W.lines_unix], ["crlf", W.lines_dos]], f.lines))], W.save)
	if (!d) return
	like("wrap", d.has("wrap"))
	like("check", d.has("check"))
	view.wrap(likes.wrap)
	const set = d.get("charset"), lines = d.get("lines")
	if (set !== f.charset) {
		const a = await choose(say("charset_ask", sets.find(s => s[0] === set)[1]), "", [["read", W.read_as], ["save", W.save_as]])
		if (a === "read" && (!f.dirty || await choose(say("unsaved", look(base(f.path))), W.unsaved_text, [["yes", W.lose]]))) return again(f, set).catch(complain)
		if (a === "save") return store(Object.assign(f, { charset: set, lines }))
	}
	if (lines !== f.lines) store(Object.assign(f, { lines }))
}

// The files beside the text
let folder = ""
async function browse(path) {
	const d = await call("/files?" + query({ user, path })).catch(e => complain(e))
	if (!d) return
	folder = d.path
	const head = el("header"), name = el("b", d.path === "." ? W.home : look(base(d.path))), ul = el("ul"), back = el("a", null, "btn bare icon-only")
	name.title = look(d.path)
	back.href = "/files?" + query({ user, path: d.path })
	back.title = back.ariaLabel = W.files
	back.append(icon("folder"))
	head.append(back, name, ...(d.path === "." ? [] : [press("rise", W.up, () => browse(parent(d.path)))]))
	ul.append(...d.files.filter(f => !f.odd && !f.lost).map(f => {
		const li = el("li"), a = el("a", null, f.dir ? "folder" : ""), p = d.path === "." ? f.name : d.path + "/" + f.name
		a.dataset.to = p
		a.href = (f.dir ? "/files?" : "/files/edit?") + query({ user, path: p })
		a.title = look(f.name)
		a.append(icon(f.dir ? "folder" : "file"), el("span", look(f.name)))
		a.onclick = e => { if (e.metaKey || e.ctrlKey || e.shiftKey) return; e.preventDefault(); f.dir ? browse(p) : load(p) }
		if (p === now?.path) a.ariaCurrent = "true"
		li.append(a)
		return li
	}))
	side.replaceChildren(head, ul)
}

// Begin with the file of the page, and then the others of its address.
const rest = new URLSearchParams(location.search).getAll("path").slice(1), row = +location.hash.slice(1)
open_.push(take(first))
turn(open_[0])
if (row > 0) view.go(row)
browse(parent(first.path))
;(async () => {
	for (const path of rest.slice(0, 20)) if (!open_.some(f => f.path === path)) try { open_.push(take(await call("/files/edit?" + query({ user, path })))) } catch (e) { complain(e) }
	if (rest.length) mark()
})()
}
