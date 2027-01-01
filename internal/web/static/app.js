// Everything here makes pages quicker to use. They work without it too, apart from windows, uploads and the search.
const $ = (s, at = document) => at.querySelector(s), $$ = (s, at = document) => [...at.querySelectorAll(s)]
const words = $("#words")?.dataset ?? {}
const el = (tag, text, cls) => { const e = document.createElement(tag); if (text != null) e.textContent = text; if (cls) e.className = cls; return e }

// look is a name of a file for the eyes. A name on a disk may be any bytes, and those that are no text travel as signs
// nobody uses, see Show and Look in Go.
const look = s => s.replace(/[\u{10fe00}-\u{10feff}\x80-\x9f\u200b-\u200f\u2028-\u202e\u2060-\u206f\ufeff]/gu, c => {
	const b = c.codePointAt(0) - 0x10fe00
	return b < 0 || b > 127 ? "\ufffd" : b === 92 ? "\\" : b === 127 ? "␡" : String.fromCodePoint(b === 32 ? 0x2423 : 0x2400 + b)
})

// toast says something for a moment, with a button when something can still be done about it.
function toast(text, more, run) {
	if (!text) return
	$(".toast")?.remove()
	const t = el("div", text, "toast")
	t.role = "status"
	if (more) { const b = el("button", more); b.type = "button"; b.onclick = () => { t.remove(); run() }; t.append(b) }
	document.body.append(t)
	setTimeout(() => t.remove(), more ? 9000 : 4500)
}

async function call(url, options = {}) {
	let r
	try {
		r = await fetch(url, { ...options, headers: { Accept: "application/json", ...options.headers } })
	} catch {
		throw { text: words.offline }
	}
	const d = await r.json().catch(() => ({}))
	if (r.status === 401 && !options.stay) { location.href = "/login?next=" + encodeURIComponent(location.pathname + location.search); throw {} }
	if (!r.ok) throw d.error ?? { text: words.failed }
	return d
}

// Windows
const open = d => { if (d && !d.open) { d.showModal(); $("[autofocus]", d)?.focus() } }
document.addEventListener("click", e => {
	const at = s => e.target.closest?.(s)
	let b
	if (b = at("[data-open]")) {
		const d = document.getElementById(b.dataset.open)
		if (b.dataset.fill) fillForm($("form", d), JSON.parse(b.dataset.fill))
		if (b.dataset.action) $("form", d).setAttribute("action", b.dataset.action)
		open(d)
	} else if (b = at("[data-close]")) b.closest("dialog").close()
	else if (e.target.tagName === "DIALOG" && !["secrets"].includes(e.target.id)) {
		const r = e.target.getBoundingClientRect()
		if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) e.target.close()
	} else if (b = at("[data-copy]")) {
		const text = b.parentElement.querySelector("code").textContent
		navigator.clipboard.writeText(text).then(() => { const old = b.textContent; b.textContent = words.copied; setTimeout(() => b.textContent = old, 1500) })
	} else if (at("[data-menu]")) document.body.classList.toggle("menu")
	else if (at("[data-search]")) search()
	else if (b = at("[data-passkey]")) showKey(b)
	else if (at("[data-theme-next]")) {
		const order = ["", "light", "dark"], now = document.documentElement.dataset.theme ?? ""
		const next = order[(order.indexOf(now) + 1) % 3]
		if (next) document.documentElement.dataset.theme = next; else delete document.documentElement.dataset.theme
		try { next ? localStorage.setItem("theme", next) : localStorage.removeItem("theme") } catch {}
		toast(words[next || "auto"])
	}
})

function fillForm(f, values) {
	f.reset()
	for (const [k, v] of Object.entries(values)) for (const i of f.querySelectorAll(`[name="${CSS.escape(k)}"]`)) {
		if (i.type === "checkbox") i.checked = Array.isArray(v) ? v.map(String).includes(i.value) : !!v
		else if (i.type === "radio") i.checked = i.value === String(v)
		else i.value = v ?? ""
	}
	depend(f)
}

function ask(title, yes) {
	const d = $("#ask")
	$("h2", d).textContent = title
	$("p", d).hidden = true
	$("[data-yes]", d).textContent = yes || words.done
	return new Promise(done => {
		let answer = false
		$("[data-yes]", d).onclick = () => { answer = true; d.close() }
		$("[data-no]", d).onclick = () => d.close()
		d.onclose = () => done(answer)
		d.showModal()
	})
}

// Something that is shown once
function secrets(answer) {
	const d = $("#secrets"), box = $(".fields", d)
	$("p", d).textContent = answer.message ?? ""
	box.replaceChildren(...answer.show.map(s => {
		const f = el("div", null, "field")
		if (s.name) f.append(el("span", s.name, "label"))
		if (s.image) {
			const i = el("img", null, "qr")
			i.src = s.image
			i.alt = "QR"
			f.append(i)
		}
		if (s.value) {
			const c = el("div", null, s.value.includes("\n") ? "copy long" : "copy"), b = el("button", words.copy)
			b.type = "button"
			b.dataset.copy = ""
			c.append(el("code", s.value), b)
			f.append(c)
		}
		if (s.file) {
			const a = el("a", words.save + " " + s.file, "btn")
			a.href = "data:application/octet-stream;base64," + btoa(s.value)
			a.download = s.file
			f.append(a)
		}
		if (s.link) {
			const a = el("a", s.link)
			a.href = s.link
			a.target = "_blank"
			a.rel = "noopener noreferrer"
			f.append(a)
		}
		return f
	}))
	return new Promise(done => { d.onclose = done; d.oncancel = e => e.preventDefault(); d.showModal() })
}

// Work in the background, with its log
async function watch(id) {
	const d = $("#work"), pre = $("pre", d), state = $(".state", d), bar = $("progress", d), stop = $("[data-stop]", d)
	let shut = false
	stop.onclick = () => { stop.disabled = true; call(`/tasks/${id}/stop`, { method: "POST" }).catch(e => toast(e.text)) }
	d.onclose = () => shut = true
	d.showModal()
	for (;;) {
		let t
		try { t = await call("/tasks/" + id) } catch { await new Promise(r => setTimeout(r, 2000)); if (shut) return "shut"; continue }
		$("h2", d).textContent = t.title[document.documentElement.lang] ?? t.title.en
		if (t.log) {
			const end = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30
			pre.hidden = false
			pre.textContent = t.log
			if (end) pre.scrollTop = pre.scrollHeight
		}
		if (bar.hidden = !t.all) bar.value = 0
		else { bar.max = t.all; bar.value = t.done }
		stop.hidden = !t.stop
		if (t.state !== "running") {
			state.className = "state " + (t.state === "done" ? "on" : "bad")
			state.textContent = t.state === "done" ? words.done : (t.error?.[document.documentElement.lang] ?? words.failed)
			$("p", d).hidden = true
			if (t.state === "done" && !shut) { await new Promise(r => setTimeout(r, 700)); d.onclose = null; d.close() }
			else if (!shut) await new Promise(r => d.onclose = r)
			return t.state
		}
		if (shut) return "shut"
		await new Promise(r => setTimeout(r, 1000))
	}
}

// Forms
function wrong(form, err) {
	$$(".err", form).forEach(x => x.remove())
	$$("[aria-invalid]", form).forEach(x => x.removeAttribute("aria-invalid"))
	if (!err?.text) return
	const p = el("p", err.text, "err")
	p.role = "alert"
	// The fields of a part of the settings have its name in front: app.start
	const f = err.field && (form.querySelector(`[name="${CSS.escape(err.field)}"]:not([type=hidden], :disabled)`) ?? form.querySelector(`[name$=".${CSS.escape(err.field)}"]:not([type=hidden], :disabled)`))
	if (f) {
		f.closest("details:not([open])")?.setAttribute("open", "")
		f.setAttribute("aria-invalid", "true")
		const box = f.closest(".field") ?? f.closest("label") ?? f.parentElement
		box.append(p)
		f.focus()
	} else if (form.querySelector("input:not([type=hidden]), textarea, select")) (form.querySelector(".acts") ?? form.lastElementChild).before(p)
	else toast(err.text)
}

document.addEventListener("submit", async e => {
	const f = e.target
	if (f.method !== "post" || "plain" in f.dataset) return
	e.preventDefault()
	if (f.dataset.confirm && !await ask(f.dataset.confirm, f.dataset.yes)) return
	const b = e.submitter ?? $("button", f)
	const body = new URLSearchParams(new FormData(f, e.submitter?.name ? e.submitter : undefined))
	for (const i of $$("[data-under]", f)) body.set(i.name, i.dataset.under + "/" + i.value)
	b?.setAttribute("aria-busy", "true")
	if (b) b.disabled = true
	try {
		const d = await call(f.getAttribute("action") || location.pathname, { method: "POST", body })
		wrong(f)
		if (f.dataset.then) return handlers[f.dataset.then](d, f)
		f.closest("dialog")?.close()
		if (d.show) await secrets(d)
		else if (!d.task) toast(d.message)
		if (d.task) { const end = await watch(d.task); if (end === "failed" && d.go) d.go = "/tasks/" + d.task }
		if (d.go && d.go !== location.pathname) location.href = d.go
		else await fresh()
	} catch (err) {
		if (err instanceof Error) throw err
		wrong(f, err)
	} finally {
		b?.removeAttribute("aria-busy")
		if (b) b.disabled = false
	}
})

// A list whose entries can be dragged to another place, with the mouse or a finger: data-sort="where to tell it". For the
// keyboard there are buttons beside it.
document.addEventListener("pointerdown", e => {
	const grip = e.target.closest?.("[data-grip]"), li = grip?.closest("li"), list = li?.parentElement
	if (!list?.dataset.sort || e.button || list.dataset.busy) return
	e.preventDefault()
	const place = () => [...list.children].indexOf(li), from = place()
	const move = e => {
		// One that is taller than its neighbour must not jump back and forth, so it has to pass the middle of it.
		for (let n; (n = li.previousElementSibling) && e.clientY < middle(n);) n.before(li)
		for (let n; (n = li.nextElementSibling) && e.clientY > middle(n);) n.after(li)
	}
	const middle = n => { const r = n.getBoundingClientRect(); return r.top + r.height / 2 }
	const key = e => { if (e.key === "Escape") end(e) }
	const end = async e => {
		removeEventListener("pointermove", move)
		removeEventListener("pointerup", end)
		removeEventListener("pointercancel", end)
		removeEventListener("keydown", key)
		li.classList.remove("moving")
		const to = place()
		if (to === from) return
		if (e.type !== "pointerup") return list.insertBefore(li, list.children[from + (from > to ? 1 : 0)] ?? null)
		list.dataset.busy = "true"
		try {
			toast((await call(list.dataset.sort, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ page: list.dataset.page, at: from + 1, to: to + 1 }) })).message)
		} catch (err) {
			toast(err.text)
		}
		await fresh()
	}
	li.classList.add("moving")
	addEventListener("pointermove", move)
	addEventListener("pointerup", end)
	addEventListener("pointercancel", end)
	addEventListener("keydown", key)
})

// fresh loads the page again without losing the place
async function fresh() {
	const r = await fetch(location.href, { headers: { Accept: "text/html" } }).catch(() => null)
	if (!r?.ok) return location.reload()
	const next = new DOMParser().parseFromString(await r.text(), "text/html")
	const look = d => (d.querySelector(".name")?.innerHTML ?? "") + (d.querySelector('link[href^="/brand/colour/"]')?.getAttribute("href") ?? "")
	if (look(document) !== look(next)) return location.reload() // the name, the logo or the colour of the panel changed
	$("main").replaceWith(next.querySelector("main"))
	setup()
}

// Parts of a page that show themselves only for some choices: data-show="kind=node,python"
function depend(form) {
	// What appears can decide about more, so this runs until nothing changes.
	for (let i = 0, was = ""; i < 5; i++) {
		const now = $$("[data-show]", form).map(x => showing(form, x)).join()
		if (now === was) break
		was = now
	}
}
function showing(form, x) {
	const now = new FormData(form)
	x.hidden = !x.dataset.show.split(";").every(rule => {
		const [name, values] = rule.split("=")
		const v = String(now.get(name) ?? "")
		return values === "*" ? v !== "" : values.split(",").includes(v)
	})
	$$("input, select, textarea", x).forEach(i => i.disabled = x.hidden)
	return x.hidden
}
document.addEventListener("input", e => {
	// A long list of choices with a search field above it: data-filter="id of the list"
	if (e.target.dataset?.filter) {
		const words = e.target.value.trim().toLocaleLowerCase(document.documentElement.lang)
		const list = document.getElementById(e.target.dataset.filter)
		$$("label, [data-item]", list).forEach(l => l.hidden = !l.textContent.toLocaleLowerCase(document.documentElement.lang).includes(words))
		$$("[data-shelf]", list).forEach(s => s.hidden = !$("[data-item]:not([hidden])", s))
		$$("[data-none]", list).forEach(n => n.hidden = !!$("[data-item]:not([hidden])", list))
		return
	}
	if (e.target.form) depend(e.target.form)
})
document.addEventListener("change", e => {
	if ("go" in e.target.dataset) e.target.form.submit()
	if ("set" in e.target.dataset) for (const [k, v] of Object.entries(JSON.parse(e.target.selectedOptions[0].dataset.with ?? "{}"))) e.target.form.elements[k].value = v
})

// Search
let found
async function search() {
	const d = $("#search"), i = $("input", d), ul = $("ul", d)
	open(d)
	i.value = ""
	i.focus()
	found = await call("/search")
	const show = () => {
		const q = i.value.toLocaleLowerCase(document.documentElement.lang).trim()
		const hits = found.filter(h => (h.title + " " + h.note).toLocaleLowerCase(document.documentElement.lang).includes(q)).slice(0, 12)
		ul.replaceChildren(...(hits.length ? hits.map((h, n) => {
			const li = el("li"), a = el("a")
			a.href = h.path
			a.role = "option"
			a.ariaSelected = String(n === 0)
			a.append(el("span", h.title), el("small", h.note))
			li.append(a)
			return li
		}) : [el("li", words.nothing, "none")]))
	}
	i.oninput = show
	i.onkeydown = e => {
		const all = $$("a", ul), n = all.findIndex(a => a.ariaSelected === "true")
		if (e.key === "Enter") { e.preventDefault(); all[n]?.click() }
		else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
			e.preventDefault()
			const next = all[(n + (e.key === "ArrowDown" ? 1 : all.length - 1)) % all.length]
			all.forEach(a => a.ariaSelected = String(a === next))
			next?.scrollIntoView({ block: "nearest" })
		}
	}
	show()
}
document.addEventListener("keydown", e => {
	if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k" && $("#search")) { e.preventDefault(); search() }
	if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s" && $(".editor")) { e.preventDefault(); $(".editor").form.requestSubmit() }
	if (e.key === "Escape") document.body.classList.remove("menu")
	if (e.key === "Tab" && e.target.classList?.contains("editor") && !e.shiftKey) { e.preventDefault(); e.target.setRangeText("\t", e.target.selectionStart, e.target.selectionEnd, "end") }
})

// One file as plain bytes. The file manager has uploads of its own.
async function upload(url, file, on) {
	return new Promise((done, no) => {
		const x = new XMLHttpRequest()
		x.open("PUT", url)
		x.setRequestHeader("Accept", "application/json")
		x.upload.onprogress = e => on(e.loaded / Math.max(e.total, 1))
		x.onload = () => { let d = {}; try { d = JSON.parse(x.responseText) } catch {} x.status < 300 ? done(d) : no(d.error ?? { text: words.failed }) }
		x.onerror = () => no({ text: words.offline })
		x.send(file)
	})
}
document.addEventListener("change", async e => {
	const i = e.target
	if (i.dataset.into && i.files[0]) {
		// The text of a file goes into a field, to be looked at before it is sent.
		if (i.files[0].size > 2 << 20) return toast(words.big)
		document.getElementById(i.dataset.into).value = await i.files[0].text()
		i.value = ""
		return
	}
	if (!i.dataset.put || !i.files[0]) return
	const bar = $("#upload"), p = $("progress", bar)
	bar.hidden = false
	try {
			const u = new URL(i.dataset.put, location.href)
			u.searchParams.set("name", i.files[0].name)
			const d = await upload(u, i.files[0], x => p.value = x * 100)
			bar.hidden = true
			toast(d.message)
			if (d.task) await watch(d.task)
		} catch (err) { toast(err.text) }
	bar.hidden = true
	await fresh()
})

// Passkeys. Bytes travel as base64url.
const toBytes = s => Uint8Array.from(atob(s.replaceAll("-", "+").replaceAll("_", "/")), c => c.charCodeAt(0))
const toText = b => btoa(String.fromCharCode(...new Uint8Array(b))).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "")
const keyList = ids => (ids ?? []).map(id => ({ type: "public-key", id: toBytes(id) }))
const send = (url, data) => call(url, { method: "POST", stay: true, headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) })
const keyError = err => err instanceof DOMException ? { text: err.name === "InvalidStateError" ? words.havekey : words.nokey } : err

// The browser asks for one, and this is what the panel wants to know about it
async function useKey(q) {
	const k = await navigator.credentials.get({ publicKey: { challenge: toBytes(q.challenge), rpId: q.host, timeout: q.timeout, userVerification: "required", allowCredentials: keyList(q.have) } })
	const r = k.response
	return { id: toText(k.rawId), client: toText(r.clientDataJSON), data: toText(r.authenticatorData), sign: toText(r.signature), handle: r.userHandle ? toText(r.userHandle) : "" }
}

// Signing in with one, or using it as the second step
async function showKey(b) {
	$$(".gate .err").forEach(x => x.remove())
	b.disabled = true
	try {
		const q = (await send("/login/passkey/start", { second: "second" in b.dataset })).data
		const d = await send(b.dataset.passkey, { ...await useKey(q), next: b.dataset.next ?? "" })
		location.href = d.go
	} catch (err) {
		b.disabled = false
		const p = el("p", keyError(err).text, "err")
		p.role = "alert"
		b.after(p)
	}
}

const handlers = {
	// The browser makes a passkey, the panel keeps the public half of it
	async passkey(d, f) {
		const q = d.data
		try {
			const k = await navigator.credentials.create({ publicKey: {
				challenge: toBytes(q.challenge), rp: { id: q.host, name: q.name }, user: { id: toBytes(q.user.id), name: q.user.email, displayName: q.user.name || q.user.email },
				pubKeyCredParams: q.algorithms.map(alg => ({ type: "public-key", alg })), timeout: q.timeout, attestation: "none", excludeCredentials: keyList(q.have),
				authenticatorSelection: { residentKey: "required", requireResidentKey: true, userVerification: "required" },
			} })
			const done = await send("/account/passkeys", { name: f.elements.name.value, id: toText(k.rawId), client: toText(k.response.clientDataJSON), object: toText(k.response.attestationObject) })
			f.closest("dialog").close()
			f.reset()
			if (done.show) await secrets(done)
			else toast(done.message)
			if (done.go !== location.pathname) location.href = done.go
			else await fresh()
		} catch (err) { wrong(f, keyError(err)) }
	},
	// The answer of a database
	result(d, f) {
		const box = $("#result")
		box.replaceChildren(...(d.data ?? []).map(r => {
			const c = el("section", null, "card")
			if (!r.columns?.length) { const b = el("div", `${r.affected} ${words.changed}`, "body"); c.append(b); return c }
			const s = el("div", null, "scroll"), t = el("table"), h = el("tr"), b = el("tbody")
			h.append(...r.columns.map(x => el("th", x)))
			b.append(...(r.rows ?? []).map(row => { const tr = el("tr"); tr.append(...row.map(v => v === null ? el("td", "NULL", "dim") : el("td", v, "mono"))); return tr }))
			const th = el("thead")
			th.append(h)
			t.append(th, b)
			s.append(t)
			c.append(s)
			const foot = el("footer")
			foot.append(el("small", `${(r.rows ?? []).length} ${words.rows}${r.more ? " · " + words.more : ""}`))
			c.append(foot)
			return c
		}))
	},
	// The picture for the phone
	totp(d) {
		const w = $("#totp")
		$("img", w).src = d.data.qr
		$("code", w).textContent = d.data.secret
		open(w)
	},
	// A command and what it says
	async command(d, f) {
		const pre = $("#out")
		pre.hidden = false
		for (;;) {
			const t = await call("/tasks/" + d.task)
			pre.textContent = "$ " + f.elements.command.value + "\n" + (t.log || "")
			if (t.state !== "running") { if (t.error) pre.textContent += "\n▲ " + (t.error[document.documentElement.lang] ?? ""); break }
			await new Promise(r => setTimeout(r, 700))
		}
		pre.scrollTop = pre.scrollHeight
		f.elements.command.select()
	},
}

// Parts that keep themselves up to date
const timers = new Set()
function setup() {
	timers.forEach(clearInterval)
	timers.clear()
	$$("form").forEach(depend)
	if (window.PublicKeyCredential) $$("[data-passkey], [data-keys]").forEach(x => x.hidden = false)
	$$("[data-refresh]").forEach(x => timers.add(setInterval(async () => {
		if (document.hidden || $("dialog[open]")) return
		const u = new URL(location.href)
		u.searchParams.set("part", x.dataset.part)
		const r = await fetch(u, { headers: { Accept: "text/html" } }).catch(() => null)
		if (r?.ok && x.isConnected) x.innerHTML = await r.text()
	}, x.dataset.refresh * 1000)))
	const task = $("main [data-task]")
	if (task) watch(task.dataset.task).then(end => { if (end !== "shut") fresh() })
}
setup()
