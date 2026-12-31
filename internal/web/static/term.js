// The terminal in the browser. xterm.js draws it; this file connects it with the panel.
import { Terminal } from "/static/xterm-6.0.0/xterm.mjs"
import { FitAddon } from "/static/xterm-6.0.0/addon-fit.mjs"

// xterm.js puts its styles into <style> elements and style="…" attributes. The rules of this panel forbid both, because
// that is also how foreign text could dress up a page. Style sheets a script makes itself are allowed, so they go there.
const make = document.createElement, set = Element.prototype.setAttribute
document.createElement = function (tag, ...more) {
	if (String(tag).toLowerCase() !== "style") return make.call(this, tag, ...more)
	const sheet = new CSSStyleSheet(), e = make.call(this, "template")
	for (const k of ["textContent", "innerText"]) Object.defineProperty(e, k, { get: () => "", set: v => sheet.replaceSync(v) })
	document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet]
	e.remove = () => { document.adoptedStyleSheets = document.adoptedStyleSheets.filter(s => s !== sheet); Element.prototype.remove.call(e) }
	return e
}
Element.prototype.setAttribute = function (k, v) { if (k === "style") this.style.cssText = v; else set.call(this, k, v) }

const box = document.querySelector("[data-term]"), at = s => box.querySelector(s)
const screen = at(".screen"), state = at(".state"), keys = at(".keys"), tools = at("[data-tools]"), start = at("[data-start]"), gate = at("[data-gate]"), told = box.dataset
let term, fit, line, open = false, took = 0, ctrl = false, bye = false

const say = (kind, text) => { state.className = "state " + kind; state.textContent = text }

// The colours of the panel. The browser only tells the real value of a variable where it is used.
function colours() {
	const probe = document.createElement("i"), of = name => { probe.style.color = `var(${name})`; return getComputedStyle(probe).color }
	box.append(probe)
	const t = { background: of("--bg"), foreground: of("--ink"), cursor: of("--warm"), cursorAccent: of("--bg"), selectionBackground: of("--sky"), scrollbarSliderBackground: of("--line"), scrollbarSliderHoverBackground: of("--edge"), scrollbarSliderActiveBackground: of("--edge") }
	;["black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"].forEach((c, i) => { t[c] = of("--t" + i); t["bright" + c[0].toUpperCase() + c.slice(1)] = of("--t" + (i + 8)) })
	probe.remove()
	return t
}

const letters = () => { try { return Math.min(28, Math.max(9, +localStorage.getItem("letters") || 14)) } catch { return 14 } }

function send(data) {
	if (!open || line.readyState !== 1) return
	const b = typeof data === "string" ? new TextEncoder().encode(data) : data
	for (let i = 0; i < b.length; i += 16384) line.send(b.subarray(i, i + 16384)) // the panel takes small pieces
}

function draw() {
	if (term) return
	term = new Terminal({ fontFamily: getComputedStyle(document.documentElement).getPropertyValue("--mono"), fontSize: letters(), lineHeight: 1.15, cursorBlink: !matchMedia("(prefers-reduced-motion: reduce)").matches, scrollback: 5000, minimumContrastRatio: 4.5, theme: colours() })
	fit = new FitAddon()
	term.loadAddon(fit)
	term.open(screen)
	term.onData(d => {
		if (ctrl && d.length === 1) {
			const c = d.toUpperCase().charCodeAt(0)
			if (c >= 63 && c <= 95) d = String.fromCharCode(c === 63 ? 127 : c & 31)
			hold(false)
		}
		send(d)
	})
	term.onBinary(d => send(Uint8Array.from(d, c => c.charCodeAt(0))))
	term.onResize(({ cols, rows }) => { if (open && line.readyState === 1) line.send(JSON.stringify({ cols, rows })) })
	term.attachCustomKeyEventHandler(e => {
		if (e.type === "keydown" && e.ctrlKey && e.shiftKey && e.code === "KeyC" && term.hasSelection()) { e.preventDefault(); navigator.clipboard.writeText(term.getSelection()); return false }
		return true
	})
	new ResizeObserver(() => { if (!screen.hidden && screen.clientHeight) fit.fit() }).observe(screen)
	const again = () => term.options.theme = colours()
	new MutationObserver(again).observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] })
	matchMedia("(prefers-color-scheme: dark)").addEventListener("change", again)
}

function begin(word = "") {
	if (open || line?.readyState === 0) return
	screen.hidden = keys.hidden = tools.hidden = false
	if (gate) gate.hidden = true
	if (start) start.hidden = true
	box.classList.add("live")
	draw()
	term.reset()
	if (matchMedia("(max-width: 640px)").matches) whole(true)
	fit.fit()
	box.scrollIntoView({ block: "nearest" })
	term.focus()
	say("busy", told.wordWait)
	let why = ""
	took = 0
	bye = false
	line = new WebSocket(new URL(told.term, location.href.replace(/^http/, "ws")))
	line.binaryType = "arraybuffer"
	line.onopen = () => line.send(JSON.stringify({ cols: term.cols, rows: term.rows, word }))
	line.onmessage = e => {
		if (typeof e.data !== "string") {
			const b = new Uint8Array(e.data)
			term.write(b, () => { // tells the panel now and then how far the screen is
				took += b.length
				if (took >= 32768 && line.readyState === 1) { line.send(JSON.stringify({ took })); took = 0 }
			})
			return
		}
		const m = JSON.parse(e.data)
		if (m.open) { open = true; say("on", told.wordOpen); if (term.cols) line.send(JSON.stringify({ cols: term.cols, rows: term.rows })) }
		if (m.end && !bye) { why = m.end; if (m.error) say("bad", m.end); else say("", m.end) }
	}
	line.onclose = () => {
		open = false
		if (bye) say("", why = told.wordShut)
		else if (!why) say("bad", why = told.wordLost)
		term.write(`\r\n\x1b[0m\x1b[2m— ${why}\x1b[0m\r\n`)
		tools.hidden = keys.hidden = true
		box.classList.remove("live")
		whole(false)
		if (gate) { gate.hidden = false; gate.querySelector("form").reset() }
		if (start) { start.hidden = false; start.lastChild.textContent = told.wordAgain }
	}
}

// Whole window: on a phone the keyboard covers half of the page, and the visible part tells its own size.
function whole(on) {
	box.classList.toggle("whole", on)
	document.documentElement.classList.toggle("whole-page", on)
	at("[data-whole]").ariaPressed = String(on)
	room()
}
function room() {
	const v = window.visualViewport
	if (!v || !box.classList.contains("whole")) return
	box.style.setProperty("--room", v.height + "px")
	box.style.setProperty("--from", v.offsetTop + "px")
}
window.visualViewport?.addEventListener("resize", room)
window.visualViewport?.addEventListener("scroll", room)

function hold(on) { ctrl = on; at("[data-key=ctrl]").ariaPressed = String(on) }

function press(b) {
	const arrow = { up: "A", down: "B", right: "C", left: "D" }[b.dataset.key]
	if (b.dataset.key === "ctrl") hold(!ctrl)
	else if (arrow) send((term.modes.applicationCursorKeysMode ? "\x1bO" : "\x1b[") + arrow)
	else send(b.dataset.text ?? { esc: "\x1b", tab: "\t", stop: "\x03" }[b.dataset.key])
}
keys.addEventListener("pointerdown", e => e.preventDefault()) // the keyboard of the phone stays open
keys.addEventListener("click", e => { const b = e.target.closest("button"); if (b) { press(b); term.focus() } })

tools.addEventListener("click", e => {
	const b = e.target.closest("button")
	if (!b) return
	if (b.dataset.letters) {
		term.options.fontSize = Math.min(28, Math.max(9, term.options.fontSize + +b.dataset.letters))
		try { localStorage.setItem("letters", term.options.fontSize) } catch {}
		fit.fit()
	} else if ("whole" in b.dataset) whole(!box.classList.contains("whole"))
	else { bye = true; line?.close(1000) }
	term.focus()
})
start?.addEventListener("click", () => begin())
handlers.root = d => begin(d.data.word) // the password was right, see app.js
at("[data-rootkey]")?.addEventListener("click", async e => { // or a passkey
	const f = gate.querySelector("form"), b = e.currentTarget
	wrong(f)
	b.disabled = true
	try {
		const q = await call(f.action + "/passkey", { method: "POST" })
		handlers.root(await call(f.action, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ key: await useKey(q.data) }) }))
	} catch (err) {
		wrong(f, keyError(err))
		if (err instanceof TypeError) throw err
	} finally { b.disabled = false }
})
window.addEventListener("beforeunload", e => { if (open) e.preventDefault() })
