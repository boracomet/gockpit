// The documentation: colours, language, copying a command, the part that is being read, and the search.
const root = document.documentElement, keep = (k, v) => { try { localStorage.setItem('gockpit-' + k, v) } catch {} }, tr = root.lang == 'tr', $$ = s => [...document.querySelectorAll(s)]
const button = document.getElementById('theme'), paint = () => button?.setAttribute('aria-pressed', root.dataset.theme == 'dark')
button?.addEventListener('click', () => { root.dataset.theme = root.dataset.theme == 'dark' ? 'light' : 'dark'; keep('theme', root.dataset.theme); paint() }); paint()
for (const a of $$('.switches a[data-lang]')) a.addEventListener('click', () => { keep('lang', a.dataset.lang); a.hash = '' })

if (navigator.clipboard) for (const c of $$('.code')) {
  const b = document.createElement('button'), say = tr ? 'Kopyala' : 'Copy'; b.type = 'button'; b.textContent = say; c.append(b)
  b.addEventListener('click', async () => { try { await navigator.clipboard.writeText(c.querySelector('code').textContent); b.textContent = tr ? 'Kopyalandı' : 'Copied'; setTimeout(() => { b.textContent = say }, 1600) } catch {} })
}
const all = document.querySelector('.guides details'); if (all && matchMedia('(max-width: 860px)').matches) all.open = false
const parts = new Map($$('.parts a').map(a => [a.hash.slice(1), a])), heads = $$('article h2')
if (parts.size) { const at = () => { let now = null; for (const h of heads) if (h.getBoundingClientRect().top < 140) now = h; for (const [id, a] of parts) a.classList.toggle('now', id == now?.id) }; addEventListener('scroll', at, { passive: true }); at() }

const box = document.querySelector('.find')
if (box) {
  box.hidden = false
  const input = box.querySelector('input'), list = box.querySelector('.found'), low = s => s.toLocaleLowerCase(root.lang); let words
  const load = () => words ??= fetch(new URL(`guide-${box.dataset.words}.json${new URL(import.meta.url).search}`, import.meta.url)).then(r => r.json()).then(w => w.map(x => [...x, low(x[1]), low(x[2]), low(x[3])]))
  input.addEventListener('focus', () => load().catch(() => { words = null }))
  input.addEventListener('input', async () => {
    const ask = low(input.value.trim()).split(/\s+/).filter(Boolean); if (!ask.length) { list.replaceChildren(); return }
    let rows; try { rows = await load() } catch { words = null; return }
    const hits = rows.map(x => { let n = 0; for (const w of ask) { const s = (x[5].includes(w) ? 6 : 0) + (x[4].includes(w) ? 4 : 0) + (x[6].includes(w) ? 1 : 0); if (!s) return null; n += s } return [n, x] }).filter(Boolean).sort((a, b) => b[0] - a[0]).slice(0, 7)
    list.replaceChildren(...hits.map(([, x]) => { const a = document.createElement('a'), b = document.createElement('b'), s = document.createElement('span'); a.href = x[0]; b.textContent = x[2] || x[1]; s.textContent = x[2] ? x[1] : x[3].slice(0, 80); a.append(b, s); return a }))
    if (!hits.length) list.textContent = box.dataset.none
  })
  input.addEventListener('keydown', e => { if (e.key == 'Enter') { const a = list.querySelector('a'); if (a) location.href = a.href } if (e.key == 'Escape') { input.value = ''; list.replaceChildren() } })
}
