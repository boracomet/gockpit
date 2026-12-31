// The file manager: one window or two side by side. The list on the page works without it; this makes it quick.
{
const fm = $("#fm"), W = JSON.parse(fm.dataset.words), lang = document.documentElement.lang
const say = (k, ...v) => W[k].replace(/%s/g, () => v.shift())
const query = o => new URLSearchParams(Object.entries(o).filter(([, v]) => v != null))
const icon = n => $(`[data-i="${n}"]`, $("#icons").content).firstElementChild.cloneNode(true)
const mk = (what, props, ...kids) => {
	const [tag, ...cls] = what.split("."), e = document.createElement(tag)
	if (cls.length) e.className = cls.join(" ")
	for (const [k, v] of Object.entries(props ?? {})) {
		if (v == null || v === false) continue
		if (k.startsWith("on")) e.addEventListener(k.slice(2), v)
		else if (k === "value" || k === "checked") e[k] = v
		else e.setAttribute(k, v === true ? "" : v)
	}
	e.append(...kids.flat().filter(k => k != null && k !== false))
	return e
}
const button = (i, text, run, props) => mk("button", { type: "button", onclick: run, ...props }, i && icon(i), text)
const small = (i, text, run, props) => mk("button.bare.icon-only", { type: "button", onclick: run, "aria-label": text, title: text, ...props }, icon(i))
const sleep = ms => new Promise(r => setTimeout(r, ms))
const post = (op, body, user) => call(`/files/${op}?user=${user}`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) })
const complain = e => { if (e instanceof Error) throw e; toast(e.text) }

// Paths and names
const join = (dir, name) => dir === "." ? name : dir + "/" + name
const parent = p => p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "."
const base = p => p.slice(p.lastIndexOf("/") + 1)
const inside = (p, dir) => p === dir || p.startsWith(dir + "/")
const ending = n => (/[^.]\.([^.]+)$/.exec(n)?.[1] ?? "").toLowerCase()
const low = s => s.toLocaleLowerCase(lang)

const show = p => p.normalize("NFC").split("/").map(n => n.replace(/^\s+|\s+$|[\x00-\x1f\x7f\\]/g, m => [...new TextEncoder().encode(m)].map(b => String.fromCodePoint(0x10fe00 + b)).join(""))).join("/") // like Show in Go

function bytes(n) {
	for (const u of ["B", "KB", "MB", "GB"]) {
		if (n < 1024) return (u === "B" || n >= 100 ? Math.round(n) : Math.round(n * 10) / 10).toLocaleString(lang) + " " + u
		n /= 1024
	}
	return n.toFixed(1) + " TB"
}
const when = new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeStyle: "short" })
const time = at => when.format(at * 1000)

// Kinds of files
const kinds = {
	image: "png jpg jpeg gif webp avif bmp ico svg", film: "mp4 webm", sound: "mp3 wav ogg m4a flac", archive: "zip tar gz tgz zst tzst xz txz bz2 tbz2",
	code: "php phtml js mjs cjs ts tsx jsx css scss less html htm xml json yml yaml py rb sh sql vue twig tpl go rs java c h", text: "txt md log csv ini conf env htaccess htpasswd toml lock map",
}
const kindOf = f => f.dir ? "folder" : Object.keys(kinds).find(k => kinds[k].split(" ").includes(ending(f.name) || f.name.slice(1))) ?? "file"
const drawn = { folder: "folder", image: "image", film: "film", sound: "sound", archive: "archive", code: "code", text: "text", file: "file" }
const shown = f => !f.dir && !f.odd && !f.lost && ["image", "film", "sound"].includes(kindOf(f))
const packed = f => !f.dir && /\.(zip|tar|tar\.gz|tgz|tar\.zst|tzst|tar\.xz|txz|tar\.bz2|tbz2)$/i.test(f.name)
const written = f => !f.dir && !f.odd && !f.lost && f.size <= 2 << 20 && !shown(f) && !packed(f) && !/^(exe|dll|so|bin|iso|dmg|pdf|docx?|xlsx?|pptx?|woff2?|ttf|otf|eot|psd|ai|avi|mov|mkv|gz|zst|xz|bz2|7z|rar|sqlite3?|db|class|jar|pyc|phar|swf)$/.test(ending(f.name))
const kindName = f => f.dir ? W.folder : f.odd ? W.special : ending(f.name) ? ending(f.name).toUpperCase() : W.file

// What somebody likes is kept in the browser
const keep = { two: false, view: "list", sort: "name", down: false, hidden: true, tree: true, tree2: false }
try { Object.assign(keep, JSON.parse(localStorage.getItem("files") ?? "{}")) } catch {}
const treeOf = () => keep.two ? "tree2" : "tree" // two windows have less room for it
const phone = matchMedia("(max-width: 860px)")
const save = () => { try { localStorage.setItem("files", JSON.stringify(keep)) } catch {} }

// Windows that ask something
function form(title, parts, yes, send, cls) {
	return new Promise(done => {
		let answer = null
		const b = mk("button.main", null, yes)
		const f = mk("form", null, mk("h2", null, title), ...parts, mk("div.acts", null, button(null, W.cancel, () => d.close()), b))
		const d = mk("dialog" + (cls ? "." + cls : ""), { "aria-label": title }, f)
		f.addEventListener("submit", async e => {
			e.preventDefault()
			b.disabled = true
			try {
				answer = await send(new FormData(f), e.submitter) ?? true
				d.close()
			} catch (err) {
				if (err instanceof Error) throw err
				wrong(f, err)
			} finally { b.disabled = false }
		})
		d.addEventListener("close", () => { d.remove(); done(answer) })
		document.body.append(d)
		d.showModal()
		const i = $("[autofocus]", d) ?? $("input", d)
		i?.focus()
		if (i?.type === "text") i.setSelectionRange(0, i.dataset.stem ?? i.value.length)
	})
}
function box(title, parts, acts, cls = "big") {
	const d = mk("dialog." + cls, { "aria-label": title }, mk("div.body", null, mk("h2", null, title), ...parts, mk("div.acts", null, ...acts(() => d.close()), button(null, W.close, () => d.close()))))
	d.addEventListener("close", () => d.remove())
	document.body.append(d)
	d.showModal()
	return d
}
function choose(title, text, answers) {
	return new Promise(done => {
		let answer = null
		const d = mk("dialog", { "aria-label": title }, mk("div.body", null, mk("h2", null, title), text && mk("p", null, text), mk("div.acts", null, button(null, W.cancel, () => d.close()),
			answers.map(([v, label], i) => mk("button" + (i === answers.length - 1 ? ".main" : ""), { type: "button", onclick: () => { answer = v; d.close() } }, label)))))
		d.addEventListener("close", () => { d.remove(); done(answer) })
		document.body.append(d)
		d.showModal()
		$("button.main", d).focus()
	})
}
const field = (name, label, props, hint) => mk("div.field", null, mk("label", { for: "x-" + name }, label), mk("input", { id: "x-" + name, name, type: "text", required: true, autocomplete: "off", spellcheck: "false", autocapitalize: "off", ...props }), hint && mk("small", null, hint))
const tick = (name, label, on, hint) => mk("label.check", null, mk("input", { type: "checkbox", name, checked: on }), mk("span", null, mk("b", null, label), hint && mk("small", null, hint)))

// A menu at the pointer or below a button. The browser closes it when somebody presses beside it.
function menu(at, items, label) {
	const back = document.activeElement
	const m = mk("div.pop", { role: "menu", popover: "auto", "aria-label": label }, items.map(x => x === "-" ? mk("hr", { role: "separator" }) :
		mk("button", { type: "button", role: x.on == null ? "menuitem" : "menuitemcheckbox", "aria-checked": x.on == null ? null : String(x.on), tabindex: "-1", disabled: x.off, onclick: () => { m.hidePopover(); x.run() } },
			x.icon ? icon(x.icon) : mk("i"), mk("span", null, x.text), x.key && mk("kbd", null, x.key))))
	document.body.append(m)
	m.showPopover()
	const r = at.getBoundingClientRect?.() ?? { left: at.x, bottom: at.y, top: at.y }
	m.style.left = Math.max(8, Math.min(r.left, innerWidth - m.offsetWidth - 8)) + "px"
	m.style.top = Math.max(8, r.bottom + m.offsetHeight + 8 > innerHeight ? Math.max(r.top - m.offsetHeight - 4, 8) : r.bottom + 4) + "px"
	const all = $$("button:not(:disabled)", m)
	all[0]?.focus()
	m.addEventListener("toggle", e => { if (e.newState === "closed") { const had = m.contains(document.activeElement) || document.activeElement === document.body; m.remove(); if (had && back?.isConnected) back.focus() } })
	m.addEventListener("keydown", e => {
		const i = all.indexOf(document.activeElement)
		const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: -1 }[e.key]
		if (to != null) { e.preventDefault(); all.at(to % all.length).focus() }
		else if (e.key === "Tab") { e.preventDefault(); m.hidePopover() }
		else if (e.key.length === 1) all.find((b, n) => n > i && low(b.textContent).startsWith(low(e.key)))?.focus()
		e.stopPropagation()
	})
}

// Work that takes longer, below the windows: uploads, and tasks of the server
const dock = mk("div.fm-work", { role: "status", hidden: true })
class Job {
	constructor(title) {
		this.bar = mk("progress", { "aria-label": title })
		this.text = mk("small")
		this.acts = mk("span.acts")
		this.el = mk("div.job", null, mk("div", null, mk("b", null, title), this.text), this.bar, this.acts)
		dock.append(this.el)
		dock.hidden = false
	}
	show(done, all, text) {
		if (all > 0) { this.bar.max = all; this.bar.value = Math.min(done, all) } else this.bar.removeAttribute("value")
		this.text.textContent = text
	}
	can(...acts) { this.acts.replaceChildren(...acts) }
	end(bad) {
		if (!bad) return this.shut()
		this.el.classList.add("bad")
		this.bar.remove()
		this.text.textContent = bad
		this.can(small("x", W.close, () => this.shut()))
	}
	shut() { this.el.remove(); dock.hidden = !dock.children.length }
}
const share = (done, all) => all > 0 ? say("of", bytes(done), bytes(all)) : bytes(done)

// follow shows a task until it is over.
async function follow(id, title) {
	const j = new Job(title ?? W.working)
	for (;;) {
		const t = await call("/tasks/" + id).catch(() => null)
		if (t) {
			$("b", j.el).textContent = t.title[lang] ?? t.title.en
			if (t.state !== "running") { j.end(t.state === "done" ? "" : t.error?.[lang] ?? words.failed); return t.state === "done" }
			j.show(t.done ?? 0, t.all ?? 0, t.done ? [t.all || t.done > 9999 ? share(t.done, t.all) : t.done, look(t.what ?? "")].filter(Boolean).join(" · ") : "")
			j.can(t.stop && small("x", W.stop, async () => { try { await call(`/tasks/${id}/stop`, { method: "POST" }) } catch (e) { complain(e) } }) || "")
		}
		await sleep(document.hidden ? 3000 : 700)
	}
}

// put sends an operation. When a name is there already, somebody decides, and it goes once more.
async function put(op, body, user, many) {
	for (let exists = body.exists; ;) {
		try { return await post(op, { ...body, exists }, user) } catch (e) {
			if (e.code !== "exists") throw e
			exists = await taken(e.text, many)
			if (!exists) throw {}
		}
	}
}
const taken = (text, many) => choose(text, many ? W.taken_many : "", [...(many ? [["skip", W.skip]] : []), ["both", W.both], ["replace", W.replace]])

async function after(d, text) {
	if (d.task) { refresh(); if (!await follow(d.task)) return refresh() }
	if (text ?? d.message) toast(text ?? d.message)
	await refresh()
}

// Copying and moving, also between two accounts
async function carry(move, from, paths, user, to) {
	if (!paths.length) return
	const same = from === user && parent(paths[0]) === to
	if (same && move) return
	try {
		const d = await put(move ? "move" : "copy", { paths, to, into: user, exists: same ? "both" : undefined }, from, paths.length > 1)
		await after(d)
		// What was put here is chosen now, so the next key means it.
		if (here.user === user && here.path === to) await here.go(to, { push: false, same: true, select: (d.data?.names ?? paths).map(base) })
	} catch (e) { complain(e) }
}

// The folders as a tree
class Tree {
	constructor(label, pick) {
		this.pick = pick
		this.el = mk("ul.tree", { role: "tree", "aria-label": label })
		this.el.addEventListener("click", e => {
			const li = e.target.closest("li")
			if (!li) return
			if (e.target.closest(".twist")) this.turn(li)
			else pick(li.dataset.to)
		})
		this.el.addEventListener("keydown", e => {
			const li = e.target.closest("li"), all = $$("li", this.el).filter(x => x.offsetParent), i = all.indexOf(li), open = li?.getAttribute("aria-expanded")
			const to = { ArrowDown: all[i + 1], ArrowUp: all[i - 1], Home: all[0], End: all.at(-1) }[e.key]
			if (to) this.focus(to)
			else if (e.key === "ArrowRight") open === "false" ? this.turn(li) : open && this.focus($("li", li))
			else if (e.key === "ArrowLeft") open === "true" ? this.turn(li) : this.focus(li.parentElement.closest("li"))
			else if (e.key === "Enter" || e.key === " ") pick(li.dataset.to)
			else return
			e.preventDefault()
			e.stopPropagation()
		})
	}
	focus(li) { if (!li) return; $$("li[tabindex='0']", this.el).forEach(x => x.tabIndex = -1); li.tabIndex = 0; li.focus() }
	item(b, top) {
		return mk("li", { role: "treeitem", tabindex: "-1", "data-to": b.path, "aria-expanded": b.more ? String(!!b.open) : null }, mk("span", null, b.more ? mk("i.twist", null, icon("right")) : mk("i"), icon(top ? "home" : "folder"), mk("span", null, look(b.name))),
			b.open && mk("ul", { role: "group" }, (b.under ?? []).map(x => this.item(x))))
	}
	async turn(li) {
		if (li.getAttribute("aria-expanded") === "true") { li.setAttribute("aria-expanded", "false"); $("ul", li)?.remove(); return }
		const under = await call("/files/tree?" + query({ user: this.user, path: li.dataset.to })).catch(() => [])
		$("ul", li)?.remove()
		li.setAttribute("aria-expanded", "true")
		li.append(mk("ul", { role: "group" }, under.map(x => this.item(x))))
	}
	async show(user, path, again) {
		if (again || user !== this.user || !$(`[data-to="${CSS.escape(path)}"]`, this.el)) {
			this.user = user
			const all = await call("/files/tree?" + query({ user, path: ".", to: path })).catch(() => null)
			if (!all || this.user !== user) return
			this.el.replaceChildren(this.item({ name: W.home, path: ".", more: true, open: true, under: all }, true))
		}
		$$("[aria-selected], [tabindex='0']", this.el).forEach(x => { x.removeAttribute("aria-selected"); x.tabIndex = -1 })
		const li = $(`[data-to="${CSS.escape(path)}"]`, this.el) ?? $("li", this.el)
		li?.setAttribute("aria-selected", "true")
		if (li) li.tabIndex = 0
		li?.firstElementChild.scrollIntoView({ block: "nearest" })
	}
}

// places fills a list with the accounts and websites somebody may open.
let places = []
function placing(select, user, path) {
	const at = user + "|"
	const best = places.find(p => p.user === user)?.sites.filter(s => inside(path, s.path) || inside(path, s.path.split("/", 2).join("/"))).sort((a, b) => b.path.length - a.path.length)[0]
	select.replaceChildren(...places.map(p => {
		const all = [mk("option", { value: p.user + "|sites" }, places.length > 1 ? say("all_of", p.name) : W.all_files), ...p.sites.map(s => mk("option", { value: p.user + "|" + s.path }, s.name))]
		return places.length > 1 ? mk("optgroup", { label: p.name }, all) : all
	}).flat())
	select.value = at + (best?.path ?? "sites")
}

// Pane is one window.
class Pane {
	constructor(n) {
		Object.assign(this, { n, files: [], list: [], rows: [], on: new Set(), cur: 0, from: 0, path: "sites", user: +fm.dataset.user, typed: "" })
		this.place = mk("select.place", { "aria-label": W.place, onchange: () => { const [u, ...p] = this.place.value.split("|"); this.go(p.join("|"), { user: +u, near: true }) } })
		this.crumbs = mk("nav.path", { "aria-label": W.folder })
		this.filter = mk("input.filter", { type: "search", placeholder: W.filter, "aria-label": W.filter, oninput: () => { this.cur = 0; this.draw() }, onkeydown: e => {
			if (e.key === "Escape") { this.filter.value = ""; this.draw(); this.focus() }
			else if (e.key === "ArrowDown" || e.key === "Enter") { e.preventDefault(); this.focus() }
		} })
		this.tree = new Tree(W.folders, p => this.go(p))
		this.head = mk("div.row.titles", { role: "row" }, mk("span.c", { role: "columnheader" }, this.every = mk("input", { type: "checkbox", "aria-label": W.choose_all, onchange: () => this.all(this.every.checked) })),
			[["name", W.name], ["size", W.size], ["kind", W.kind], ["at", W.changed]].map(([k, t]) => mk("span." + (k === "name" ? "called" : k), { role: "columnheader" }, mk("button", { type: "button", "data-sort": k, onclick: () => sortBy(k) }, t))),
			mk("span.mode", { role: "columnheader" }, W.rights), mk("span.more", { role: "columnheader", "aria-label": W.more }))
		this.body = mk("div.rows-of", { role: "rowgroup" })
		this.grid = mk("div.list", { role: "grid", "aria-multiselectable": "true" }, mk("div", { role: "rowgroup" }, this.head), this.body)
		this.foot = mk("small", { "aria-live": "polite" })
		this.el = mk("section.pane", { "aria-label": say(n ? "right_window" : "left_window") },
			mk("header", null, small("rise", W.up, () => this.up()), this.place, this.crumbs, small("refresh", W.reload, () => this.go(this.path, { push: false, same: true })), this.filter),
			mk("div.pane-body", null, mk("aside", null, this.tree.el), this.grid), mk("footer", null, this.foot))
		this.el.addEventListener("focusin", () => enter(this))
		this.el.addEventListener("pointerdown", () => enter(this))
		this.crumbs.addEventListener("click", e => {
			const a = e.target.closest("a")
			if (!a) return this.type()
			if (e.metaKey || e.ctrlKey || e.shiftKey) return
			e.preventDefault()
			this.go(a.dataset.to)
		})
		this.grid.addEventListener("click", e => this.click(e))
		this.grid.addEventListener("dblclick", e => { const i = this.of(e); if (i >= 0 && !e.target.closest("a, button, input")) open_(this, this.list[i]) })
		this.grid.addEventListener("contextmenu", e => {
			const i = this.of(e)
			e.preventDefault()
			if (i >= 0 && !this.on.has(this.list[i].name)) this.pick(i)
			else if (i < 0) this.all(false)
			choices(this, e.clientX || e.clientY ? { x: e.clientX, y: e.clientY } : this.rows[this.cur] ?? this.grid)
		})
		this.grid.addEventListener("keydown", e => this.key(e))
		this.grid.addEventListener("scroll", () => { if (this.rows.length < this.list.length && this.grid.scrollTop + this.grid.clientHeight * 2 > this.grid.scrollHeight) this.some(300) }, { passive: true })
	}

	of(e) { const r = e.target.closest?.("[data-n]"); return r ? +r.dataset.n : -1 }
	link(f) {
		const path = join(this.path, f.name), user = this.user
		if (f.dir) return "/files?" + query({ user, path })
		if (written(f)) return "/files/edit?" + query({ user, path })
		return shown(f) || packed(f) ? "/files/info?" + query({ user, path }) : "/files/get?" + query({ user, path })
	}

	// go shows a folder. near takes the next one above when it is not there.
	async go(path, { user = this.user, push = true, same, select, near = same } = {}) {
		const turn = this.turn = Symbol()
		this.el.setAttribute("aria-busy", "true")
		try {
			const d = await call("/files?" + query({ user, path }))
			if (turn !== this.turn) return true
			this.fill(d, same, select)
			if (push) remember(true)
			return true
		} catch (e) {
			if (turn !== this.turn || e instanceof Error) throw e
			if (e.code === "conflict" && !this.files.length) this.fill({ path, user, files: [], problem: e.text })
			else if (near && path !== "." && e.code === "not_found") return this.go(parent(path), { user, push, near })
			else toast(e.text)
			return false
		} finally { if (turn === this.turn) this.el.removeAttribute("aria-busy") }
	}

	fill(d, same, select) {
		const top = this.grid.scrollTop, was = this.on, near = this.list[this.cur]?.name, had = this.grid.contains(document.activeElement)
		Object.assign(this, { path: d.path, user: d.user, files: d.files ?? [], can: d.can, packs: d.packs ?? [], problem: d.problem?.[lang] ?? d.problem, cut: d.more })
		if (same) this.on = new Set(this.files.filter(f => was.has(f.name)).map(f => f.name))
		else { this.on = new Set(); this.cur = 0; this.filter.value = "" }
		if (select) this.on = new Set(select)
		this.draw()
		if (same || select) this.cur = Math.max(0, this.list.findIndex(f => f.name === (select?.[0] ?? near)), 0)
		this.mark()
		placing(this.place, this.user, this.path)
		this.way()
		if (keep[treeOf()]) this.tree.show(this.user, this.path, same)
		this.grid.scrollTop = same ? top : 0
		if (select) this.rows[this.cur]?.scrollIntoView({ block: "nearest" })
		if (had || select) this.focus()
		this.grid.dataset.to = this.path
		this.grid.setAttribute("aria-label", look(this.path))
	}

	// way is the path to this folder. A press beside its parts turns it into a field.
	way() {
		const parts = this.path === "." ? [] : this.path.split("/")
		const a = (p, text, i) => mk("a", { href: "/files?" + query({ user: this.user, path: p }), "data-to": p, title: look(p), "aria-current": p === this.path ? "location" : null, draggable: "false", "aria-label": i ? text : null }, i ? icon(i) : text)
		this.crumbs.replaceChildren(a(".", W.home, "home"), ...parts.flatMap((n, i) => [mk("i", { "aria-hidden": "true" }, "/"), a(parts.slice(0, i + 1).join("/"), look(n))]), small("edit", W.type_path, () => this.type()))
		this.crumbs.scrollLeft = this.crumbs.scrollWidth
	}
	type() {
		const list = mk("datalist", { id: "way-" + this.n }), i = mk("input", { value: this.path, list: list.id, "aria-label": W.type_path, spellcheck: "false", autocapitalize: "off", autocomplete: "off" })
		let dir = null, over = false
		const end = () => { if (!over) { over = true; this.way() } }
		const fill = async () => {
			const at = i.value.includes("/") ? i.value.slice(0, i.value.lastIndexOf("/")) || "." : "."
			if (at === dir) return
			dir = at
			const all = await call("/files/tree?" + query({ user: this.user, path: at })).catch(() => [])
			if (dir === at) list.replaceChildren(...all.map(b => mk("option", { value: b.path })))
		}
		i.addEventListener("input", fill)
		i.addEventListener("blur", end)
		i.addEventListener("keydown", async e => {
			if (e.key === "Escape") { end(); this.focus() }
			else if (e.key === "Enter") { e.preventDefault(); if (await this.go(i.value.trim().replace(/^\/+|\/+$/g, "") || ".")) { end(); this.focus() } }
			e.stopPropagation()
		})
		this.crumbs.replaceChildren(i, list)
		i.focus()
		i.select()
		fill()
	}
	up() { const was = base(this.path); if (this.path !== ".") this.go(parent(this.path), { select: [was] }) }

	draw() {
		const q = low(this.filter.value.trim())
		this.list = this.files.filter(f => (keep.hidden || !f.name.startsWith(".")) && (!q || low(look(f.name)).includes(q))).sort(order)
		this.rows = []
		this.cur = Math.min(this.cur, Math.max(this.list.length - 1, 0))
		this.grid.classList.toggle("as-tiles", keep.view === "tiles")
		this.grid.setAttribute("aria-rowcount", this.list.length + 1)
		$$("[data-sort]", this.head).forEach(b => { const on = b.dataset.sort === keep.sort; b.parentElement.ariaSort = on ? keep.down ? "descending" : "ascending" : "none" })
		this.body.replaceChildren()
		this.some(300)
		if (!this.list.length) this.body.append(mk("div.none", null, icon(q ? "search" : "folder"), mk("h2", null, this.problem ? W.no_files : q ? words.nothing : W.empty), mk("p", null, this.problem ?? (q || !this.can ? "" : W.empty_hint)), this.problem && "new" in fm.dataset && mk("a.btn.main", { href: "/sites/new" }, W.new_site)))
		this.mark()
	}
	some(n) {
		const end = Math.min(this.rows.length + n, this.list.length), more = []
		for (let i = this.rows.length; i < end; i++) more.push(this.row(this.list[i], i))
		this.rows.push(...more)
		this.body.append(...more)
		if (n > 0 && more.length) this.mark()
	}
	row(f, i) {
		const name = look(f.name), k = kindOf(f), path = join(this.path, f.name)
		const pic = k === "image" && keep.view === "tiles" && !f.lost && f.size > 0 && f.size < 8 << 20 ? mk("img", { src: "/files/view?" + query({ user: this.user, path, at: f.at }), alt: "", loading: "lazy", decoding: "async", draggable: "false", onerror: e => e.target.replaceWith(icon("image")) }) : icon(drawn[k])
		return mk("div.row", { role: "row", tabindex: "-1", draggable: "true", "data-n": i, "data-to": f.dir && !f.lost ? path : null, "aria-rowindex": i + 2, class: "row " + k + (f.name.startsWith(".") ? " faint" : "") },
			mk("span.c", { role: "gridcell" }, mk("input", { type: "checkbox", tabindex: "-1", "aria-label": say("choose", name) })),
			mk("span.called", { role: "gridcell" }, mk("span.pic", null, pic), mk("a", { href: this.link(f), tabindex: "-1", draggable: "false", title: name }, name),
				f.link && mk("span.chip" + (f.lost ? ".bad" : ""), { title: f.to ? "→ " + look(f.to) : null }, f.lost ? W.link_lost : W.link), f.alien && mk("span.chip", { title: W.alien_hint }, W.alien)),
			mk("span.size", { role: "gridcell" }, f.sum ?? (f.dir ? "" : bytes(f.size))), mk("span.kind", { role: "gridcell" }, kindName(f)), mk("span.at", { role: "gridcell" }, time(f.at)), mk("span.mode", { role: "gridcell" }, f.mode),
			mk("span.more", { role: "gridcell" }, mk("button.bare.icon-only", { type: "button", tabindex: "-1", "aria-label": say("more_of", name), title: W.more }, icon("dots"))))
	}
	mark() {
		const cut = clip?.move && clip.user === this.user ? new Set(clip.paths) : null
		this.rows.forEach((r, i) => {
			const f = this.list[i], on = this.on.has(f.name)
			r.ariaSelected = String(on)
			r.tabIndex = i === this.cur ? 0 : -1
			$("input", r).checked = on
			r.classList.toggle("cut", !!cut?.has(join(this.path, f.name)))
		})
		const on = this.chosen(), sum = on.reduce((n, f) => n + (f.dir ? 0 : f.size), 0)
		this.every.checked = on.length > 0 && on.length === this.list.length
		this.every.indeterminate = on.length > 0 && on.length < this.list.length
		this.foot.textContent = [say("things", this.list.length) + (this.list.length < this.files.length ? " " + say("of_all", this.files.length) : ""), on.length && say("chosen", on.length), sum && bytes(sum), this.cut && W.cut_off].filter(Boolean).join(" · ")
		if (here === this) tools()
	}

	chosen() { return this.list.filter(f => this.on.has(f.name)) }
	paths(all = this.chosen()) { return all.map(f => join(this.path, f.name)) }
	all(on) { this.on = new Set(on ? this.list.map(f => f.name) : []); this.mark() }
	pick(i, how) {
		const f = this.list[i]
		if (!f) return
		if (how === "range") for (let n = Math.min(this.from, i); n <= Math.max(this.from, i); n++) this.on.add(this.list[n].name)
		else {
			if (how !== "toggle") this.on = new Set([f.name])
			else if (!this.on.delete(f.name)) this.on.add(f.name)
			this.from = i
		}
		this.cur = i
		this.mark()
	}
	focus(i = this.cur) {
		while (i >= this.rows.length && this.rows.length < this.list.length) this.some(500)
		const r = this.rows[i]
		if (!r) { this.grid.tabIndex = -1; return this.grid.focus({ preventScroll: true }) }
		this.rows.forEach((x, n) => x.tabIndex = n === i ? 0 : -1)
		this.cur = i
		r.focus({ preventScroll: true })
		r.scrollIntoView({ block: "nearest" })
	}

	click(e) {
		const i = this.of(e), f = this.list[i]
		if (e.target.closest(".titles")) return
		if (!f) { if (e.target.closest(".rows-of") || e.target === this.grid) this.all(false); return }
		const mod = e.metaKey || e.ctrlKey
		if (e.target.closest(".more button")) {
			if (!this.on.has(f.name)) this.pick(i)
			return choices(this, e.target.closest("button"))
		}
		if (e.target.matches("input")) return this.pick(i, e.shiftKey ? "range" : "toggle")
		if (e.target.closest("a") && !mod && !e.shiftKey) { e.preventDefault(); this.cur = i; return open_(this, f) }
		e.preventDefault()
		if (e.shiftKey && !mod) this.on = new Set()
		this.pick(i, e.shiftKey ? "range" : mod || matchMedia("(pointer: coarse)").matches ? "toggle" : "")
		this.focus(i)
	}

	key(e) {
		if (e.target.matches("input") && e.key === " " || e.target.closest(".titles") || e.altKey && e.key !== "ArrowUp" && e.key !== "Enter") return
		const n = this.list.length, mod = e.ctrlKey || e.metaKey, k = e.key.length === 1 ? e.key.toLowerCase() : e.key, f = this.list[this.cur], act = (id, ...a) => { if (can(id, this)) does[id].run(this, this.chosen(), ...a) }
		const wide = keep.view === "tiles" ? Math.max(1, this.rows.findIndex(r => r.offsetTop > (this.rows[0]?.offsetTop ?? 0))) : 1
		const page = Math.max(1, Math.floor(this.grid.clientHeight / (this.rows[0]?.offsetHeight || 40)) - 1) * wide
		let to = { ArrowDown: this.cur + wide, ArrowUp: this.cur - wide, Home: 0, End: n - 1, PageDown: this.cur + page, PageUp: this.cur - page }[k]
		if (wide > 1 || keep.view === "tiles") to ??= { ArrowRight: this.cur + 1, ArrowLeft: this.cur - 1 }[k]
		if (e.altKey && k === "ArrowUp" || k === "Backspace") this.up()
		else if (to != null) {
			if (!n) return
			to = Math.max(0, Math.min(n - 1, to))
			this.focus(to)
			if (e.shiftKey) { this.on = new Set(); this.pick(to, "range") } else if (!mod) this.pick(to)
		} else if (e.altKey && k === "Enter") act("info")
		else if (k === "Enter") { if (f) open_(this, f) }
		else if (k === " " || k === "Insert") { this.pick(this.cur, "toggle"); if (k === "Insert") this.focus(Math.min(this.cur + 1, n - 1)) }
		else if (k === "Escape") { if (clip) { clip = null; panes.forEach(p => p.mark()) } else this.all(false) }
		else if (k === "F2") act("rename")
		else if (k === "Delete") act(e.shiftKey ? "erase" : "remove")
		else if (k === "F6") { if (panes[1] && keep.two) panes[1 - this.n].focus() }
		else if (k === "ContextMenu" || k === "F10" && e.shiftKey) choices(this, this.rows[this.cur] ?? this.grid)
		else if (mod && k === "a") this.all(true)
		else if (mod && k === "c") act("clip")
		else if (mod && k === "x") act("cut")
		else if (mod && k === "v") act("paste")
		else if (mod && k === "d") act("double")
		else if (mod) return
		else if (k === "/") this.filter.focus()
		else if (k.length === 1) { // to the next name that begins with what is typed
			clearTimeout(this.forget)
			this.forget = setTimeout(() => this.typed = "", 900)
			this.typed += k
			const i = [...this.list.keys()].map(i => (this.cur + (this.typed.length === 1 ? 1 : 0) + i) % n).find(i => low(look(this.list[i].name)).startsWith(low(this.typed)))
			if (i != null) { this.focus(i); this.pick(i) }
		} else return
		e.preventDefault()
	}
}

const compare = new Intl.Collator(lang, { numeric: true, sensitivity: "base" }).compare
function order(a, b) {
	if (a.dir !== b.dir) return a.dir ? -1 : 1
	const by = { name: 0, size: a.size - b.size, at: a.at - b.at, kind: compare(kindName(a), kindName(b)) }[keep.sort] || compare(a.name, b.name)
	return keep.down ? -by : by
}
function sortBy(k) {
	keep.down = keep.sort === k ? !keep.down : k === "at" || k === "size"
	keep.sort = k
	save()
	panes.forEach(p => p.draw())
}

// What can be done. when says whether it fits what is chosen; the toolbar, the menu and the keys all look here.
const one = l => l.length === 1, some = l => l.length > 0
const mac = /Mac|iPhone|iPad/.test(navigator.platform), ctrl = k => (mac ? "⌘" : "Ctrl+") + k
let clip = null, here = null
const other = p => keep.two ? panes[1 - p.n] : null
const does = {
	open: { icon: "right", text: () => W.open, when: (p, l) => one(l), run: (p, l) => open_(p, l[0]), key: "Enter" },
	edit: { icon: "edit", text: () => W.edit, when: (p, l) => some(l) && l.every(f => written(f) || ending(f.name) === "svg") && l.length < 20, run(p, l) { location.href = `/files/edit?user=${p.user}&` + new URLSearchParams(p.paths(l).map(x => ["path", x])) } },
	download: { icon: "down", text: () => W.download, when: (p, l) => some(l), run: fetchAll },
	copy: { icon: "copy", text: () => keep.two ? W.copy_over : W.copy_to, when: (p, l) => some(l) && (!other(p) || other(p).can), run: (p, l) => over(false, p, l) },
	move: { icon: "move", text: () => keep.two ? W.move_over : W.move_to, when: (p, l) => some(l) && p.can && (!other(p) || other(p).can), run: (p, l) => over(true, p, l) },
	clip: { text: () => W.copy, when: (p, l) => some(l), run: (p, l) => hold(p, l, false), key: ctrl("C") },
	cut: { text: () => W.cut, when: (p, l) => some(l) && p.can, run: (p, l) => hold(p, l, true), key: ctrl("X") },
	paste: { icon: "archive", text: () => clip ? say("paste_n", clip.paths.length) : W.paste, when: p => !!clip && p.can, async run(p) { const c = clip; if (c.move) clip = null; await carry(c.move, c.user, c.paths, p.user, p.path) }, key: ctrl("V") },
	double: { text: () => W.double, when: (p, l) => some(l) && p.can, run: (p, l) => carry(false, p.user, p.paths(l), p.user, p.path), key: ctrl("D") },
	rename: { icon: "text", text: () => W.rename, when: (p, l) => one(l) && p.can, run: rename, key: "F2" },
	remove: { icon: "trash", text: () => W.remove, when: (p, l) => some(l) && p.can, run: (p, l) => remove(p, l), key: "Del" },
	erase: { text: () => W.erase, when: (p, l) => some(l) && p.can, run: (p, l) => remove(p, l, true), key: "⇧ Del" },
	pack: { icon: "archive", text: () => W.pack, when: (p, l) => some(l) && p.can && p.packs.length > 0, run: pack },
	peek: { icon: "search", text: () => W.peek, when: (p, l) => one(l) && packed(l[0]), run: (p, l) => peek(p, l[0]) },
	unpack: { icon: "folder", text: () => W.unpack, when: (p, l) => one(l) && packed(l[0]) && p.can, run: (p, l) => unpack(p, l[0]) },
	rights: { icon: "lock", text: () => W.rights, when: (p, l) => some(l) && l.every(f => !f.link) && p.path !== ".", run: rights },
	size: { icon: "chart", text: () => W.count, when: (p, l) => some(l) && l.some(f => f.dir), run: count },
	own: { icon: "person", text: () => W.own, when: (p, l) => one(l) && inside(join(p.path, l[0].name), "sites") && p.path !== ".", run: own },
	info: { icon: "info", text: () => W.info, when: (p, l) => one(l), run: (p, l) => info(p, l[0]), key: "Alt+Enter" },
	folder: { icon: "folder", text: () => W.new_folder, when: p => p.can, run: p => make(p, true) },
	file: { icon: "file", text: () => W.new_file, when: p => p.can, run: p => make(p, false) },
	upload: { icon: "upload", text: () => W.upload_files, when: p => p.can, run: p => pickFiles(p, false) },
	uploadDir: { icon: "folder", text: () => W.upload_folder, when: p => p.can, run: p => pickFiles(p, true) },
	fetch: { icon: "globe", text: () => W.fetch, when: p => p.can, run: load },
	all: { text: () => W.choose_all, when: p => p.list.length > 0, run: p => p.all(true), key: ctrl("A") },
	scan: { icon: "shield", text: () => W.scan, when: () => "scan" in fm.dataset, run: p => { location.href = "/scan?" + query({ user: p.user }) } },
	reload: { icon: "refresh", text: () => W.reload, when: () => true, run: p => p.go(p.path, { push: false, same: true }) },
}
const can = (id, p) => !!does[id].when(p, p.chosen())
const items = (p, ids) => ids.map(id => id === "-" ? id : { ...does[id], text: does[id].text(), off: !can(id, p), run: () => does[id].run(p, p.chosen()) })
// tidy leaves out what does not fit, and lines without anything between them.
const tidy = l => l.filter(x => x === "-" || !x.off).filter((x, i, a) => x !== "-" || i > 0 && i < a.length - 1 && a[i - 1] !== "-")
function choices(p, at) {
	const l = p.chosen()
	menu(at, tidy(items(p, l.length ? ["open", "edit", "peek", "unpack", "-", "copy", "move", "clip", "cut", "paste", "double", "-", "rename", "remove", "erase", "-", "download", "pack", "-", "rights", "size", "own", "info"] : ["folder", "file", "-", "upload", "uploadDir", "fetch", "-", "paste", "all", "reload"])), l.length ? look(l[0].name) : look(p.path))
}

function hold(p, l, move) {
	clip = { user: p.user, paths: p.paths(l), move }
	panes.forEach(x => x.mark())
	toast(say(move ? "held_cut" : "held", l.length))
}

// over copies or moves to the other window, or asks where to when there is only one.
async function over(move, p, l) {
	const paths = p.paths(l), o = other(p)
	if (o) return carry(move, p.user, paths, o.user, o.path)
	let user = p.user, to = p.path
	const place = mk("select", { id: "x-place", onchange: () => { const [u, ...x] = place.value.split("|"); user = +u; go(x.join("|")) } }), at = mk("output.mono")
	const tree = new Tree(W.folders, x => go(x))
	const go = x => { to = x; at.textContent = look(x); tree.show(user, x) }
	placing(place, user, to)
	go(to)
	const ok = await form(say(move ? "move_what" : "copy_what", l.length === 1 ? look(l[0].name) : say("things", l.length)), [places.length > 1 || places[0]?.sites.length > 1 ? mk("div.field", null, mk("label", { for: "x-place" }, W.place), place) : null, mk("div.field", null, mk("span.label", null, W.to_folder), mk("div.tree-box", null, tree.el), mk("small", null, at))].filter(Boolean), move ? W.move : W.copy, async () => {})
	if (ok) carry(move, p.user, paths, user, to)
}

const stem = n => { const m = /^(.+?)(\.tar)?\.[^.]+$/.exec(n); return m ? m[1].length : n.length }
async function rename(p, [f]) {
	const ok = await form(W.rename, [field("name", W.new_name, { value: f.name, "data-stem": f.dir ? f.name.length : stem(f.name) })], W.save, async d => {
		const name = d.get("name").trim()
		if (name === f.name) return { name }
		if (name.includes("/")) throw { text: W.no_slash, field: "name" }
		await post("move", { path: join(p.path, f.name), to: join(p.path, name) }, p.user)
		return { name }
	})
	if (ok) await p.go(p.path, { push: false, same: true, select: [ok.name] })
	refresh(p)
}

async function remove(p, l, forever) {
	if (forever && !await ask(say("erase_ask", l.length === 1 ? look(l[0].name) : say("things", l.length)), W.erase)) return
	const user = p.user
	try {
		const d = await post("remove", { paths: p.paths(l), forever: !!forever }, user)
		await after(d, "")
		const ids = d.data?.names
		toast(d.message, ids?.length && W.undo, async () => { try { await after(await put("restore", { paths: ids }, user, ids.length > 1)) } catch (e) { complain(e) } })
	} catch (e) { complain(e); refresh() }
}

async function make(p, dir) {
	const ok = await form(dir ? W.new_folder : W.new_file, [field("name", W.name, { placeholder: dir ? "images" : "index.html" })], W.make, async d => {
		const path = join(p.path, d.get("name").trim())
		await post(dir ? "mkdir" : "write", dir ? { path } : { path, text: "", mark: "new" }, p.user)
		return { path }
	})
	if (!ok) return
	const inFolder = !d_(ok.path, p.path).includes("/")
	if (!dir && inFolder) return void (location.href = "/files/edit?" + query({ user: p.user, path: ok.path }))
	await p.go(p.path, { push: false, same: true, select: [d_(ok.path, p.path).split("/")[0]] })
	refresh(p)
}
const d_ = (path, dir) => dir === "." ? path : path.slice(dir.length + 1)

async function pack(p, l) {
	const kind = mk("select", { id: "x-kind", name: "kind" }, p.packs.map(k => mk("option", { value: k }, "." + k))), name = (l.length === 1 ? look(l[0].name).slice(0, l[0].dir ? undefined : stem(l[0].name)) : p.path === "sites" || p.path === "." ? W.archive : look(base(p.path)))
	try {
		const d = await form(W.pack, [mk("div.pair", null, field("name", W.archive_name, { value: name }), mk("div.field", null, mk("label", { for: "x-kind" }, W.kind), kind))], W.pack_now, d => put("pack", { paths: p.paths(l), to: join(p.path, d.get("name").trim() + "." + d.get("kind")), kind: d.get("kind") }, p.user))
		if (d) await after(d)
	} catch (e) { complain(e) }
}

const into = f => f.name.replace(/\.(tar\.\w+|\w+)$/i, "")
async function unpack(p, f, how) {
	how ??= await choose(say("unpack_what", look(f.name)), W.unpack_text, [["here", W.unpack_here], ["new", say("unpack_new", look(into(f)))]])
	if (!how) return
	try { await after(await put("unpack", { path: join(p.path, f.name), to: how === "here" ? p.path : join(p.path, into(f)) }, p.user, true)) } catch (e) { complain(e) }
}
async function peek(p, f) {
	try {
		const d = await call("/files/peek?" + query({ user: p.user, path: join(p.path, f.name) }))
		box(look(f.name), [mk("p", null, say("peek_sum", d.count, d.folders, bytes(d.bytes))), mk("div.scroll.peek", { tabindex: "0" }, mk("table", null, mk("tbody", null, d.files.map(x => mk("tr", null, mk("td.mono", null, look(x.name) + (x.dir ? "/" : "") + (x.to ? " → " + look(x.to) : "")), mk("td.num", null, x.dir ? "" : bytes(x.size)), mk("td.dim", null, x.at > 0 ? time(x.at) : "")))))), d.more && mk("small", null, W.peek_more)],
			shut => p.can ? [button("folder", W.unpack, () => { shut(); unpack(p, f) }, { class: "main" })] : [])
	} catch (e) { complain(e) }
}

function fetchAll(p, l) {
	const paths = p.paths(l)
	if (l.length === 1 && !l[0].dir) return void (location.href = "/files/get?" + query({ user: p.user, path: paths[0] }))
	const f = mk("form", { method: "post", action: "/files/all?user=" + p.user, "data-plain": true, hidden: true }, paths.map(x => mk("input", { type: "hidden", name: "path", value: x })), mk("input", { type: "hidden", name: "kind", value: "zip" }))
	document.body.append(f)
	f.submit()
	f.remove()
}

async function load(p) {
	try {
		const d = await form(W.fetch, [field("url", W.address, { type: "url", placeholder: "https://", pattern: "https://.*" }, W.fetch_hint), field("name", W.name_free, { required: null })], W.download_now, d => put("fetch", { url: d.get("url").trim(), name: d.get("name").trim() || undefined, to: p.path }, p.user))
		if (d) await after(d)
	} catch (e) { complain(e) }
}

async function count(p, l) {
	try {
		let all = 0, n = 0, more = false
		for (const f of l.filter(f => f.dir)) {
			const s = await call("/files/size?" + query({ user: p.user, path: join(p.path, f.name) }))
			f.sum = (s.more ? "> " : "") + bytes(s.bytes)
			const r = p.rows[p.list.indexOf(f)]
			if (r) $(".size", r).textContent = f.sum
			all += s.bytes
			n += s.files
			more ||= s.more
		}
		toast(say("counted", (more ? "> " : "") + bytes(all), n.toLocaleString(lang)))
	} catch (e) { complain(e) }
}

async function own(p, [f]) {
	if (!await ask(say("own_ask", look(f.name)), W.own)) return
	try { await after(await post("own", { path: join(p.path, f.name) }, p.user)) } catch (e) { complain(e) }
}

// Rights in words: who may do what, with the number beside it for those who know it.
async function rights(p, l) {
	const who = [["7", W.owner, W.owner_hint], ["4", W.group, W.group_hint], ["1", W.others, W.others_hint]], what = [W.may_read, W.may_write, W.may_run], dir = l.some(f => f.dir)
	const boxes = who.map((w, i) => what.map((t, k) => mk("input", { type: "checkbox", "aria-label": `${w[1]}: ${t}`, onchange: () => sum() })))
	const n = mk("input.code", { id: "x-mode", name: "mode", required: true, pattern: "[0-7]{3}", inputmode: "numeric", maxlength: "3", autocomplete: "off", value: l[0].mode.slice(-3), oninput: () => split() })
	const warn = mk("div.note", { hidden: true }, icon("alert"), mk("p", null, W.rights_open))
	const split = () => { if (/^[0-7]{3}$/.test(n.value)) boxes.forEach((r, i) => r.forEach((b, k) => b.checked = n.value[i] >> 2 - k & 1)); warn.hidden = !boxes[2][1].checked }
	const sum = () => { n.value = boxes.map(r => r.reduce((s, b, k) => s + (b.checked ? 4 >> k : 0), 0)).join(""); warn.hidden = !boxes[2][1].checked }
	const set = v => button(null, `${v[1]} (${v[0]})`, () => { n.value = v[0]; split() })
	split()
	try {
		const d = await form(say("rights_of", l.length === 1 ? look(l[0].name) : say("things", l.length)), [
			mk("div.scroll", null, mk("table.rights", null, mk("thead", null, mk("tr", null, mk("th"), what.map(t => mk("th", null, t)))), mk("tbody", null, who.map((w, i) => mk("tr", null, mk("td", null, mk("b", null, w[1]), mk("small", null, w[2])), boxes[i].map(b => mk("td", null, b))))))),
			mk("div.acts", null, (dir ? [["755", W.usual], ["700", W.only_me]] : [["644", W.usual], ["600", W.only_me], ["755", W.program]]).map(set)),
			mk("div.field", null, mk("label", { for: "x-mode" }, W.as_number), n), warn,
			dir && tick("deep", W.deep, false, W.deep_hint),
			dir && mk("div.field.deep", null, mk("label", { for: "x-only" }, W.deep_for), mk("select", { id: "x-only", name: "kind" }, mk("option", { value: "" }, W.deep_all), mk("option", { value: "files" }, W.deep_files), mk("option", { value: "folders" }, W.deep_folders))),
		].filter(Boolean), W.save, d => post("chmod", { paths: p.paths(l), mode: d.get("mode"), deep: d.has("deep"), kind: d.has("deep") ? d.get("kind") : undefined }, p.user))
		if (d) await after(d)
	} catch (e) { complain(e) }
}

async function info(p, f) {
	try {
		const path = join(p.path, f.name), i = await call("/files/info?" + query({ user: p.user, path }))
		const size = mk("dd", null, i.dir ? button(null, W.count_now, async e => { e.target.disabled = true; try { const s = await call("/files/size?" + query({ user: p.user, path })); size.textContent = say("counted", (s.more ? "> " : "") + bytes(s.bytes), s.files.toLocaleString(lang)) } catch (err) { complain(err) } }) : `${bytes(i.size)} (${i.size.toLocaleString(lang)} B)`)
		const line = (k, v) => v == null ? [] : [mk("dt", null, k), v instanceof Node ? v : mk("dd", null, v)]
		const plain = m => [W.owner, W.group, W.others].map((w, k) => { const x = [W.may_read, W.may_write, W.may_run].filter((_, b) => m.slice(-3)[k] >> 2 - b & 1); return `${w}: ${x.length ? x.join(", ") : W.nothing}` }).join(" · ")
		box(look(f.name), [mk("dl.facts", null, line(W.kind, kindName(i)), line(W.folder, mk("dd.mono", null, look(i.folder))), i.link ? line(W.link_to, mk("dd.mono", null, look(i.to ?? "") + (i.lost ? " — " + W.link_lost : ""))) : [], line(W.size, size), line(W.changed, time(i.at)), line(W.rights, `${i.mode} · ${plain(i.mode)}`), i.owner ? line(W.owned_by, i.owner) : [])],
			shut => [!i.link && button("lock", W.rights, () => { shut(); rights(p, [f]) }), !i.dir && button("down", W.download, () => { fetchAll(p, [f]) })].filter(Boolean))
	} catch (e) { complain(e) }
}

// open_ does what fits a file best: go into a folder, show a picture, look into an archive, edit a text.
function open_(p, f) {
	if (f.lost) return toast(W.link_lost_long)
	if (f.odd) return toast(W.special_long)
	if (f.dir) return p.go(join(p.path, f.name))
	if (shown(f)) return watchFile(p, f)
	if (packed(f)) return peek(p, f)
	if (written(f)) return void (location.href = p.link(f))
	fetchAll(p, [f])
}

function watchFile(p, f) {
	const all = p.list.filter(shown), stage = mk("div.stage"), name = mk("span"), sum = mk("small")
	let i = all.indexOf(f)
	const put_ = n => {
		i = (n + all.length) % all.length
		const x = all[i], src = "/files/view?" + query({ user: p.user, path: join(p.path, x.name), at: x.at }), k = kindOf(x)
		name.textContent = look(x.name)
		sum.textContent = [bytes(x.size), time(x.at), all.length > 1 && `${i + 1}/${all.length}`].filter(Boolean).join(" · ")
		stage.replaceChildren(k === "image" ? mk("img", { src, alt: look(x.name), onload: e => { if (e.target.naturalWidth && ending(x.name) !== "svg") sum.textContent += ` · ${e.target.naturalWidth} × ${e.target.naturalHeight}` }, onerror: () => stage.replaceChildren(mk("p", null, W.no_picture)) }) : mk(k === "film" ? "video" : "audio", { src, controls: true, autoplay: true }))
	}
	const d = box(look(f.name), [stage, sum], () => [all.length > 1 && button(null, W.back, () => put_(i - 1)), all.length > 1 && button(null, W.next, () => put_(i + 1)), button("down", W.download, () => fetchAll(p, [all[i]]))].filter(Boolean), "show")
	$("h2", d).replaceChildren(name)
	d.addEventListener("keydown", e => { const s = { ArrowRight: 1, ArrowLeft: -1 }[e.key]; if (s && all.length > 1 && !e.target.matches("video, audio")) put_(i + s) })
	d.addEventListener("close", () => { const n = p.list.indexOf(all[i]); if (n >= 0) { p.pick(n); p.focus(n) } })
	put_(i)
}

// Uploads: some files at a time, large ones in parts. After a break they go on where they stopped, even when the page was
// closed and the same file is chosen again.
const piece = 8 << 20
function pickFiles(p, dir) {
	const i = mk("input", { type: "file", multiple: true, webkitdirectory: dir, hidden: true })
	i.addEventListener("change", () => { uploads([...i.files].map(f => ({ path: f.webkitRelativePath || f.name, file: f })), p.user, p.path); i.remove() })
	document.body.append(i)
	i.click()
}
async function dropped(items) {
	const out = []
	const walk = async (entry, dir) => {
		if (entry.isFile) return void out.push({ path: dir + entry.name, file: await new Promise((y, n) => entry.file(y, n)) })
		const r = entry.createReader()
		let n = 0
		for (;;) {
			const some = await new Promise((y, n) => r.readEntries(y, n))
			if (!some.length) break
			n += some.length
			for (const x of some) await walk(x, dir + entry.name + "/")
		}
		if (!n) out.push({ path: dir + entry.name })
	}
	for (const e of [...items].map(i => i.webkitGetAsEntry?.()).filter(Boolean)) await walk(e, "")
	return out
}
async function mark_(user, path, f) {
	const sum = await crypto.subtle.digest("SHA-256", new TextEncoder().encode([user, path, f.size, f.lastModified].join("\n")))
	return [...new Uint8Array(sum)].slice(0, 16).map(b => b.toString(16).padStart(2, "0")).join("")
}
async function uploads(list, user, to) {
	if (!list.length) return
	list = list.map(x => ({ ...x, path: show(x.path) }))
	let how = "both"
	try {
		const there = (await post("clash", { paths: list.filter(x => x.file).map(x => x.path), to, deep: true }, user)).data
		if (there.length) {
			how = await choose(there.length === 1 ? say("taken_one", look(there[0])) : say("taken_some", there.length), there.length === 1 ? "" : there.slice(0, 6).map(look).join(", ") + (there.length > 6 ? " …" : ""), [["skip", W.skip], ["both", W.both], ["replace", W.replace]])
			if (!how) return
		}
	} catch (e) { return complain(e) }
	const all = list.reduce((n, x) => n + (x.file?.size ?? 0), 0), name = look(list[0].path) + (list.length > 1 ? " +" + (list.length - 1) : "")
	const j = new Job(say("uploading", name)), wait = [...list], bad = [], going = new Set(), began = Date.now()
	let done = 0, start = 0, over = false, held = null, go = null
	const moving = new Map(), sent = () => done + [...moving.values()].reduce((a, b) => a + b, 0)
	const draw = text => {
		const s = sent(), rate = (s - start) / Math.max(1, (Date.now() - began) / 1000), left = rate > 1000 ? Math.round((all - s) / rate) : 0
		j.show(all ? s : list.length - wait.length, all || list.length, text ?? [share(s, all), list.length > 1 && say("n_of", list.length - wait.length, list.length), !held && left > 1 && say("left", left > 90 ? say("minutes", Math.round(left / 60)) : say("seconds", left))].filter(Boolean).join(" · "))
	}
	const acts = () => j.can(small(held ? "play" : "pause", held ? W.go_on : W.pause, pause), small("x", W.stop, () => { over = true; go?.(); going.forEach(x => x.abort()) }))
	const pause = () => { if (held) { go(); held = go = null } else { held = new Promise(r => go = r); going.forEach(x => x.abort()) } acts(); draw(held && W.paused) }
	const send = (url, body, on) => new Promise((yes, no) => {
		const x = new XMLHttpRequest()
		going.add(x)
		x.open("PUT", url)
		x.setRequestHeader("Accept", "application/json")
		x.upload.onprogress = e => on(e.loaded)
		x.onloadend = () => going.delete(x)
		x.onload = () => { let d = {}; try { d = JSON.parse(x.responseText) } catch {} x.status < 300 ? yes(d) : no(x.status >= 502 ? { again: true } : d.error ?? { text: words.failed }) }
		x.onerror = x.onabort = () => no({ again: true })
		x.send(body)
	})
	// again tries until it works, somebody stops it, or the server says no.
	const again = async f => {
		for (let n = 0; ;) {
			if (held) await held
			if (over) throw { over: true }
			try { return await f() } catch (e) {
				if (e instanceof Error) throw e
				if (!e.again && e.text !== words.offline) throw e
				if (over || held) continue
				if (++n > 100) throw { text: words.offline }
				draw(W.waiting)
				await Promise.race([sleep(Math.min(1000 * 2 ** Math.min(n, 5), 30_000)), new Promise(r => addEventListener("online", r, { once: true }))])
			}
		}
	}
	const one = async x => {
		const path = join(to, x.path), f = x.file
		if (!f) return again(() => post("mkdir", { path }, user)).catch(e => { if (e.code !== "exists") throw e })
		const on = n => { moving.set(x, Math.min(n, f.size)); draw() }
		if (f.size <= piece) await again(() => send("/files/put?" + query({ user, path, exists: how }), f, on))
		else {
			const id = x.id = await mark_(user, path, f)
			let at = (await again(() => call("/files/part?" + query({ user, id })))).have
			if (at > f.size) at = 0
			start += at
			while (at < f.size) {
				const from = at
				on(at)
				try { at = (await again(() => send("/files/part?" + query({ user, id, at: from, size: f.size }), f.slice(from, from + piece), n => on(from + n)))).have } catch (e) {
					if (e.code !== "offset") throw e
					at = (await again(() => call("/files/part?" + query({ user, id })))).have
					if (at >= from) at = 0
				}
			}
			await again(() => post("finish", { name: id, path, size: f.size, exists: how }, user))
			x.id = null
		}
		moving.delete(x)
		done += f.size
		draw()
	}
	acts()
	draw()
	busy++
	await Promise.all([1, 2, 3].map(async () => {
		for (let x; !over && (x = wait.shift());) try { await one(x) } catch (e) {
			moving.delete(x)
			if (x.id) post("drop", { name: x.id }, user).catch(() => {})
			if (e.over) break
			bad.push(`${look(x.path)}: ${e.text ?? words.failed}`)
			if (e instanceof Error) console.error(e)
			if (e.code === "conflict") { over = true; going.forEach(x => x.abort()) } // full: the others would not fit either
		}
	}))
	busy--
	j.end(bad.length ? bad.slice(0, 3).join(" ") + (bad.length > 3 ? ` +${bad.length - 3}` : "") : "")
	if (!bad.length && !over) toast(W.uploaded)
	refresh()
}
let busy = 0
addEventListener("beforeunload", e => { if (busy) e.preventDefault() })

// Dragging: within a window, to the other one, and from the computer
let drag = null, over_ = null
const target = e => { const at = e.target.closest?.("#fm [data-to]"); return at ? { at, to: at.dataset.to, pane: panes.find(p => p.el.contains(at)) } : null }
const light = at => { if (over_ !== at) { over_?.classList.remove("drop"); over_ = at; at?.classList.add("drop") } }
document.addEventListener("dragstart", e => {
	const p = panes.find(p => p.grid.contains(e.target)), i = p?.of(e) ?? -1
	if (i < 0) return
	if (!p.on.has(p.list[i].name)) p.pick(i)
	const l = p.chosen()
	drag = { user: p.user, paths: p.paths(l), can: p.can }
	e.dataTransfer.effectAllowed = p.can ? "copyMove" : "copy"
	e.dataTransfer.setData("text/plain", l.map(f => look(f.name)).join("\n"))
	const ghost = mk("div.ghost", null, icon(l[0].dir ? "folder" : "file"), l.length === 1 ? look(l[0].name) : say("things", l.length))
	document.body.append(ghost)
	e.dataTransfer.setDragImage(ghost, 12, 12)
	setTimeout(() => ghost.remove())
})
document.addEventListener("dragend", () => { drag = null; light(null) })
for (const kind of ["dragover", "drop"]) document.addEventListener(kind, async e => {
	const files = e.dataTransfer?.types.includes("Files") && !drag
	if (!drag && !files) return
	const t = target(e) ?? (files ? { at: here.grid, to: here.path, pane: here } : null)
	if (files) e.preventDefault()
	if (!t?.pane || t.to === t.pane.path && !t.pane.can || drag && t.pane.user === drag.user && drag.paths.some(p => parent(p) === t.to || inside(t.to, p))) return light(null)
	e.preventDefault()
	if (kind === "dragover") { e.dataTransfer.dropEffect = files || !drag.can || e.ctrlKey || e.altKey ? "copy" : "move"; return light(t.at) }
	light(null)
	if (files) return uploads(await dropped(e.dataTransfer.items), t.pane.user, t.to)
	const { user, paths, can } = drag, go = move => carry(move, user, paths, t.pane.user, t.to)
	drag = null
	if (e.ctrlKey || e.altKey || !can) return go(false)
	if (e.shiftKey) return go(true)
	menu({ x: e.clientX, y: e.clientY }, [{ icon: "move", text: W.move_here, run: () => go(true) }, { icon: "copy", text: W.copy_here, run: () => go(false) }, "-", { icon: "x", text: W.cancel, run() {} }], look(t.to))
})
document.addEventListener("dragleave", e => { if (!e.relatedTarget) light(null) })

// The bar above the windows
const keys = [["Enter", "k_open"], ["F2", "k_rename"], ["Del", "k_remove"], ["⇧ Del", "k_erase"], [ctrl("C"), "k_copy"], [ctrl("X"), "k_cut"], [ctrl("V"), "k_paste"], [ctrl("D"), "k_double"], [ctrl("A"), "k_all"], ["Space", "k_pick"], ["⇧ ↑ ↓", "k_range"], ["⌫", "k_up"], ["/", "k_filter"], ["F6", "k_other"], ["Alt+Enter", "k_info"], ["⇧ F10", "k_menu"]]
const tab = n => mk("button", { type: "button", role: "tab", onclick: () => enter(panes[n]) })
const tabs = mk("div.fm-tabs", { role: "tablist", "aria-label": W.windows }, tab(0), tab(1))
const act = id => button(does[id].icon, mk("span"), () => does[id].run(here, here.chosen()), { "data-do": id })
const pull = (i, text, list, cls) => button(i, mk("span", null, text), e => menu(e.currentTarget, list(), text), { "aria-haspopup": "menu", "aria-label": text, title: text, class: cls })
const two = button("columns", mk("span", null, W.two), () => { keep.two = !keep.two; save(); split() }, { title: W.two_hint, "aria-label": W.two_hint })
const find = mk("a.btn", { title: W.search_hint, "aria-label": W.search_hint }, icon("search"), mk("span", null, W.search)), bin = mk("a.btn", { title: W.bin, "aria-label": W.bin }, icon("trash"), mk("span", null, W.bin))
const bar = mk("div.fm-bar", { role: "toolbar", "aria-label": W.tools },
	pull("plus", W.new, () => items(here, ["folder", "file"]), "main"), pull("upload", W.upload, () => items(here, ["upload", "uploadDir", "fetch"])),
	mk("span.group", null, ["download", "copy", "move", "rename", "remove", "paste"].map(act), pull("dots", W.more, () => tidy(items(here, here.on.size ? ["edit", "peek", "unpack", "pack", "-", "clip", "cut", "double", "-", "rights", "size", "own", "info", "-", "erase"] : ["all", "reload", "-", "scan"])))),
	mk("span.group.end", null, find, bin, pull("sliders", W.view, () => [
		{ text: W.as_list, on: keep.view === "list", run: () => set("view", "list") }, { text: W.as_tiles, on: keep.view === "tiles", run: () => set("view", "tiles") }, "-",
		...["name", "size", "at", "kind"].map(k => ({ text: say("sort_by", W[k === "at" ? "changed" : k]), on: keep.sort === k, run: () => sortBy(k) })), "-",
		{ text: W.show_tree, on: keep[treeOf()], run: () => set(treeOf(), !keep[treeOf()]) }, { text: W.show_hidden, on: keep.hidden, run: () => set("hidden", !keep.hidden) }, "-",
		{ icon: "info", text: W.keys, run: () => box(W.keys, [mk("dl.facts.keys", null, keys.map(([k, t]) => [mk("dt", null, mk("kbd", null, k)), mk("dd", null, W[t])]))], () => [], "keys") },
	]), two))
function set(k, v) {
	keep[k] = v
	save()
	if (k !== treeOf()) return shownPanes().forEach(p => p.draw())
	fm.classList.toggle("with-tree", v)
	if (v) shownPanes().forEach(p => p.tree.show(p.user, p.path))
}
function tools() {
	for (const b of $$("[data-do]", bar)) {
		const id = b.dataset.do, text = does[id].text()
		b.disabled = !can(id, here)
		b.title = text
		b.setAttribute("aria-label", text)
		$("span", b).textContent = id === "copy" ? W.copy : id === "move" ? W.move : text
		if (id === "paste") b.hidden = !clip
	}
	find.href = "/files/find?" + query({ user: here.user, path: here.path })
	bin.href = "/files/bin?" + query({ user: here.user })
	find.hidden = bin.hidden = !!here.problem
	;[...tabs.children].forEach((b, i) => { if (panes[i]) { b.textContent = look(base(panes[i].path)) || W.home; b.ariaSelected = String(panes[i] === here) } })
}
function enter(p) {
	if (here === p) return
	here = p
	panes.forEach(x => x.el.classList.toggle("here", x === p))
	p.crumbs.scrollLeft = p.crumbs.scrollWidth
	tools()
}

// Both windows stand in the address, so that a reload or a bookmark brings them back.
const panes = [new Pane(0), new Pane(1)], shownPanes = () => keep.two ? panes : panes.slice(0, 1)
function remember(push) {
	const q = query({ user: panes[0].user, path: panes[0].path, ...(keep.two ? { user2: panes[1].user, path2: panes[1].path } : {}) })
	if (keep.two) { keep.other = { user: panes[1].user, path: panes[1].path }; save() }
	if (location.search !== "?" + q) history[push ? "pushState" : "replaceState"](null, "", "/files?" + q)
	tools()
}
addEventListener("popstate", () => {
	const q = new URLSearchParams(location.search)
	panes[0].go(q.get("path") ?? "sites", { user: +(q.get("user") ?? fm.dataset.user), push: false })
	if (keep.two && q.has("path2")) panes[1].go(q.get("path2"), { user: +q.get("user2"), push: false })
})
const refresh = not => Promise.all(shownPanes().filter(p => p !== not && !p.problem).map(p => p.go(p.path, { push: false, same: true })))
async function split(first) {
	fm.classList.toggle("both", keep.two)
	fm.classList.toggle("with-tree", keep[treeOf()] && !(first && phone.matches))
	if (!first && keep[treeOf()]) panes[0].tree.show(panes[0].user, panes[0].path)
	two.setAttribute("aria-pressed", String(keep.two))
	panes[1].el.hidden = tabs.hidden = !keep.two
	if (keep.two) {
		const q = new URLSearchParams(first ? location.search : ""), at = q.has("path2") ? { user: +q.get("user2"), path: q.get("path2") } : keep.other ?? panes[0]
		if (!await panes[1].go(at.path, { user: at.user, push: false, near: true })) await panes[1].go("sites", { user: panes[0].user, push: false })
	} else enter(panes[0])
	remember(false)
}

// Begin with what the page already brought along.
fm.replaceChildren(bar, tabs, mk("div.fm-panes", null, panes.map(p => p.el)), dock)
if (new URLSearchParams(location.search).has("path2")) keep.two = true
enter(panes[0])
;(async () => {
	places = await call("/files/places").catch(() => [])
	const q = new URLSearchParams(location.search), select = q.get("show") ? [q.get("show")] : undefined
	if (fm.dataset.state) panes[0].fill(JSON.parse(fm.dataset.state), false, select)
	else await panes[0].go(q.get("path") ?? "sites", { user: +fm.dataset.user, push: false, select })
	await split(true)
	// Work that was going on when somebody left the page
	const tasks = await call("/tasks").catch(() => [])
	for (const t of tasks) if (t.state === "running" && t.stop) follow(t.id).then(() => refresh())
})()
}
