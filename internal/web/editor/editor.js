// The editor of the file manager: CodeMirror 6 with the languages of websites, in the colours of the panel. It lives in a
// shadow root, because only there it brings its styles along in a way the strict rules of the pages allow.
import { EditorState, Compartment } from "@codemirror/state"
import { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars, drawSelection, dropCursor, rectangularSelection, crosshairCursor } from "@codemirror/view"
import { defaultKeymap, history, historyKeymap, indentWithTab, undo, redo } from "@codemirror/commands"
import { foldGutter, foldKeymap, indentOnInput, bracketMatching, indentUnit, syntaxHighlighting, HighlightStyle, StreamLanguage } from "@codemirror/language"
import { closeBrackets, closeBracketsKeymap, autocompletion, completionKeymap } from "@codemirror/autocomplete"
import { search, searchKeymap, openSearchPanel, highlightSelectionMatches } from "@codemirror/search"
import { tags as t } from "@lezer/highlight"
import { html } from "@codemirror/lang-html"
import { css } from "@codemirror/lang-css"
import { javascript } from "@codemirror/lang-javascript"
import { php } from "@codemirror/lang-php"
import { json } from "@codemirror/lang-json"
import { sql } from "@codemirror/lang-sql"
import { xml } from "@codemirror/lang-xml"
import { markdown } from "@codemirror/lang-markdown"
import { python } from "@codemirror/lang-python"
import { yaml } from "@codemirror/lang-yaml"
import { shell } from "@codemirror/legacy-modes/mode/shell"
import { nginx } from "@codemirror/legacy-modes/mode/nginx"
import { properties } from "@codemirror/legacy-modes/mode/properties"
import { toml } from "@codemirror/legacy-modes/mode/toml"
import { ruby } from "@codemirror/legacy-modes/mode/ruby"

const old = mode => StreamLanguage.define(mode)
const languages = [
	[/\.(php\d?|phtml|inc|module|theme)$/i, () => php()],
	[/\.(html?|xhtml|vue|svelte|twig|tpl|hbs|ejs)$/i, () => html()],
	[/\.(css|scss|less)$/i, () => css()],
	[/\.(jsx?|mjs|cjs)$/i, () => javascript({ jsx: true })],
	[/\.(tsx?|mts|cts)$/i, () => javascript({ jsx: true, typescript: true })],
	[/\.(json|webmanifest|map)$/i, () => json()],
	[/\.sql$/i, () => sql()],
	[/\.(xml|svg|rss|xsl|plist)$/i, () => xml()],
	[/\.(md|markdown)$/i, () => markdown()],
	[/\.(py|wsgi)$/i, () => python()],
	[/\.ya?ml$/i, () => yaml()],
	[/\.(sh|bash|zsh)$|(^|\/)\.(bashrc|profile|bash_profile)$/i, () => old(shell)],
	[/\.toml$/i, () => old(toml)],
	[/\.(rb|ru)$|(^|\/)(Gemfile|Rakefile)$/i, () => old(ruby)],
	[/(^|\/)\.htaccess$|nginx.*\.conf$/i, () => old(nginx)],
	[/\.(ini|conf|cnf|properties|env)$|(^|\/)\.(env[\w.]*|user\.ini|editorconfig|gitconfig|npmrc)$/i, () => old(properties)],
]

const colours = syntaxHighlighting(HighlightStyle.define([
	{ tag: [t.keyword, t.operatorKeyword, t.modifier, t.tagName, t.moduleKeyword, t.controlKeyword], color: "var(--link)" },
	{ tag: [t.string, t.special(t.string), t.regexp, t.inserted], color: "var(--good)" },
	{ tag: [t.number, t.bool, t.null, t.atom, t.attributeName, t.propertyName, t.unit, t.color, t.constant(t.name)], color: "var(--warm-ink)" },
	{ tag: [t.comment, t.meta, t.processingInstruction, t.documentMeta], color: "var(--dim)", fontStyle: "italic" },
	{ tag: [t.function(t.variableName), t.function(t.propertyName), t.className, t.typeName, t.heading, t.definition(t.variableName)], fontWeight: "600" },
	{ tag: [t.invalid, t.deleted], color: "var(--bad)" },
	{ tag: t.link, color: "var(--link)", textDecoration: "underline" },
	{ tag: t.emphasis, fontStyle: "italic" },
	{ tag: t.strong, fontWeight: "700" },
]))

const look = EditorView.theme({
	"&": { height: "100%", color: "var(--ink)", backgroundColor: "var(--bg)", fontSize: "13px" },
	"&.cm-focused": { outline: "none" },
	".cm-scroller": { fontFamily: "var(--mono)", lineHeight: "1.6" },
	".cm-content": { caretColor: "var(--ink)" },
	".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--ink)" },
	".cm-gutters": { backgroundColor: "var(--bg)", color: "var(--dim)", border: "0", borderRight: "1px solid var(--line)" },
	".cm-activeLine, .cm-activeLineGutter": { backgroundColor: "color-mix(in srgb, var(--soft) 55%, transparent)" },
	".cm-activeLineGutter": { color: "var(--warm-ink)" },
	"&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection": { backgroundColor: "color-mix(in srgb, var(--fill) 30%, transparent)" },
	".cm-selectionMatch": { backgroundColor: "var(--sky)" },
	".cm-matchingBracket, &.cm-focused .cm-matchingBracket": { backgroundColor: "var(--sky)", outline: "1px solid var(--edge)" },
	".cm-nonmatchingBracket, &.cm-focused .cm-nonmatchingBracket": { backgroundColor: "transparent" }, // "<?php" at the top of a file has no end, and that is fine
	".cm-searchMatch": { backgroundColor: "var(--sand)", outline: "1px solid var(--warm)" },
	".cm-searchMatch-selected": { backgroundColor: "color-mix(in srgb, var(--warm) 45%, transparent)" },
	".cm-panels": { backgroundColor: "var(--soft)", color: "var(--ink)", borderColor: "var(--line)" },
	".cm-panels.cm-panels-bottom": { borderTop: "1px solid var(--line)" },
	".cm-panel.cm-search": { padding: "8px 34px 8px 10px", fontFamily: "system-ui, sans-serif", fontSize: "13px" },
	".cm-panel.cm-search label": { fontSize: "13px" },
	".cm-panel.cm-search [name=close]": { fontSize: "18px", color: "var(--dim)", padding: "0 8px", minHeight: "28px" },
	".cm-textfield": { backgroundColor: "var(--bg)", color: "var(--ink)", border: "1px solid var(--edge)", borderRadius: "6px", padding: "5px 8px", fontSize: "13px" },
	".cm-button": { backgroundImage: "none", backgroundColor: "var(--bg)", color: "var(--link)", border: "1px solid var(--edge)", borderRadius: "6px", padding: "5px 10px", fontSize: "13px" },
	".cm-button:active": { backgroundImage: "none", backgroundColor: "var(--sky)" },
	".cm-textfield:focus-visible, .cm-button:focus-visible": { outline: "2px solid var(--fill)", outlineOffset: "1px" },
	".cm-foldPlaceholder": { backgroundColor: "var(--soft)", border: "1px solid var(--line)", color: "var(--dim)", padding: "0 6px" },
	".cm-tooltip": { backgroundColor: "var(--bg)", color: "var(--ink)", border: "1px solid var(--line)", borderRadius: "6px" },
	".cm-tooltip-autocomplete > ul > li[aria-selected]": { backgroundColor: "var(--sky)", color: "var(--ink)" },
	".cm-specialChar": { color: "var(--bad)" },
})

// guess finds out how a file is indented, so that new lines look like the old ones.
function guess(text) {
	let tabs = 0
	const steps = {}
	let was = 0
	for (const l of text.split("\n", 400)) {
		if (l[0] === "\t") { tabs++; continue }
		const n = l.length - l.trimStart().length
		if (l.trim() && n > was) steps[n - was] = (steps[n - was] ?? 0) + 1
		if (l.trim()) was = n
	}
	const [step, often] = Object.entries(steps).sort((a, b) => b[1] - a[1])[0] ?? [4, 0]
	return tabs >= often ? "\t" : " ".repeat(Math.min(Math.max(+step, 2), 8))
}

// make opens an editor. changed is called for every change and every move of the cursor.
export function make({ root, parent, changed, words, wrap }) {
	const view = new EditorView({ root, parent })
	const wrapping = new Compartment()
	let wraps = !!wrap
	return {
		view,
		// file prepares a text, with its own history. show puts it into the window.
		file(text, name, label) {
			const lang = languages.find(([re]) => re.test(name))
			return EditorState.create({
				doc: text,
				extensions: [
					lineNumbers(), foldGutter(), highlightActiveLineGutter(), highlightSpecialChars(), history(), drawSelection(), dropCursor(), indentOnInput(),
					bracketMatching(), closeBrackets(), autocompletion({ activateOnTyping: false }), rectangularSelection(), crosshairCursor(), highlightActiveLine(), highlightSelectionMatches(),
					search(), EditorState.allowMultipleSelections.of(true), indentUnit.of(guess(text)), EditorState.tabSize.of(4), EditorState.phrases.of(words ?? {}),
					keymap.of([...closeBracketsKeymap, ...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap, ...completionKeymap, indentWithTab]),
					wrapping.of(wraps ? EditorView.lineWrapping : []), colours, look, lang ? lang[1]() : [],
					EditorView.contentAttributes.of({ "aria-label": label ?? name, spellcheck: "false", autocapitalize: "off", autocorrect: "off" }),
					EditorView.updateListener.of(u => { if (u.docChanged || u.selectionSet) changed(u.docChanged) }),
				],
			})
		},
		keep: () => view.state,
		show(state) { view.setState(state); view.dispatch({ effects: wrapping.reconfigure(wraps ? EditorView.lineWrapping : []) }) },
		text: () => view.state.doc.toString(),
		put(text) { view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } }) },
		at() { const p = view.state.selection.main.head, l = view.state.doc.lineAt(p); return [l.number, p - l.from + 1] },
		go(n) { const l = view.state.doc.line(Math.min(Math.max(n, 1), view.state.doc.lines)); view.dispatch({ selection: { anchor: l.from }, effects: EditorView.scrollIntoView(l.from, { y: "center" }) }); view.focus() },
		wrap(on) { wraps = on; view.dispatch({ effects: wrapping.reconfigure(on ? EditorView.lineWrapping : []) }) },
		find() { openSearchPanel(view) },
		undo: () => undo(view), redo: () => redo(view), focus: () => view.focus(),
	}
}
