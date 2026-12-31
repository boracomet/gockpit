// The page without its scenes: language, theme, pictures of the panel, the film. It asks for the scenes when the page stands.
import places from './stills.json'

const root = document.documentElement, $ = (q, at = document) => at.querySelector(q), $$ = (q, at = document) => [...at.querySelectorAll(q)]
const keep = (k, x) => { try { localStorage.setItem('gockpit-' + k, x) } catch { /* private window: it is forgotten, nothing else */ } }
const night = matchMedia('(prefers-color-scheme: dark)'), calm = matchMedia('(prefers-reduced-motion: reduce)'), small = matchMedia('(max-width: 900px)')
const dark = () => (root.dataset.theme || (night.matches ? 'dark' : 'light')) === 'dark'
let scenes = null

// ---------- language ----------
function speak(lang) {
  root.lang = lang
  document.title = $('title').dataset[lang]
  const about = $('meta[name=description]')
  about.content = about.dataset[lang]
  for (const b of $$('[data-lang]')) b.setAttribute('aria-pressed', b.dataset.lang === lang)
  for (const i of $$('[data-label-tr]')) i.setAttribute('aria-label', i.getAttribute('data-label-' + lang))
  panel()
}
for (const b of $$('[data-lang]')) b.onclick = () => { keep('lang', b.dataset.lang); speak(b.dataset.lang) }

// ---------- theme ----------
function shine() {
  $('#theme').setAttribute('aria-pressed', dark())
  $('meta[name=theme-color]').content = dark() ? '#1a1d21' : '#f4f6f8'
  scenes?.theme(dark())
  panel()
}
$('#theme').onclick = () => { root.dataset.theme = dark() ? 'light' : 'dark'; keep('theme', root.dataset.theme); shine() }
night.onchange = shine

// ---------- pictures of the panel, in the language and theme of the page ----------
const shot = $('#shot'), hand = $('#hand')
let near = false
function panel() {
  if (!near) return
  const look = $('input[name=look]:checked'), end = `${root.lang}-${dark() ? 'dark' : 'light'}`, src = `img/${look.value}-${end}.webp`
  if (shot.getAttribute('src') !== src) { shot.srcset = `img/${look.value}-${end}-s.webp 800w, ${src} 1600w`; shot.src = src }
  hand.src = `img/hand-${end}.webp`
  shot.alt = look.nextElementSibling.innerText.trim() + ': ' + shot.getAttribute('data-what-' + root.lang)
}
for (const i of $$('input[name=look]')) i.onchange = panel
new IntersectionObserver((list, me) => { if (list.some((e) => e.isIntersecting)) { near = true; me.disconnect(); panel() } }, { rootMargin: '600px' }).observe(shot)

// ---------- film: nothing of it is loaded before somebody asks for it ----------
$('#film-play').onclick = (e) => {
  const v = $('#film video')
  v.src = 'film.mp4'; v.hidden = false; e.currentTarget.hidden = true
  v.play().catch(() => {})
  v.focus()
}

// ---------- scenes ----------
const line = { parts: () => (small.matches ? 0.86 : 0.74), people: () => (small.matches ? 0.84 : 0.66) }
const lines = { parts: $$('#parts li'), people: $$('#people li') }
const passed = (name) => { const y = innerHeight * line[name](); return lines[name].filter((l) => l.getBoundingClientRect().top < y).length }
const load = $('#memory .stage')
const PROGRESS = {
  hero: () => Math.min(1, scrollY / innerHeight),
  parts: () => passed('parts'),
  people: () => passed('people'),
  memory: () => (load.getBoundingClientRect().top < innerHeight * 0.72 ? 1 : 0),
}
const boxes = $$('.stage')

// Somebody who wants no movement, or has no WebGL, sees the same pictures standing still.
function stand() {
  root.classList.remove('fly'); root.classList.add('stand')
  for (const box of boxes) {
    box.classList.remove('live')
    for (const i of $$('img[data-src]', box)) { i.src = i.dataset.src; i.removeAttribute('data-src') }
    $$('.word', box).forEach((w, i) => {
      const p = places[box.dataset.scene]?.[i]
      w.style.opacity = p ? 1 : 0
      if (p) { w.style.transform = 'none'; w.style.left = p[0] + '%'; w.style.top = p[1] + '%' }
    })
  }
  for (const l of [...lines.parts, ...lines.people]) l.classList.add('on')
}
let halt = false
$('#pause').onclick = (e) => { halt = !halt; e.currentTarget.setAttribute('aria-pressed', halt); scenes?.wake() }

async function fly() {
  if (calm.matches || !window.WebGL2RenderingContext) return stand()
  try {
    const { start } = await import('./scene.js')
    scenes = start({
      slots: boxes.map((box) => ({ name: box.dataset.scene, box, canvas: $('canvas', box), labels: $$('.word', box), progress: PROGRESS[box.dataset.scene] })),
      dark: dark(), still: () => halt, narrow: () => small.matches, lost: stand,
    })
    if (!scenes) return
    root.classList.add('fly')
    window.gockpit = scenes.info // for measuring
  } catch { stand() }
}
function lit() {
  for (const name of ['parts', 'people']) {
    const n = passed(name)
    lines[name].forEach((l, i) => { l.classList.toggle('on', i < n); l.classList.toggle('now', i === n - 1) })
  }
}
if (!calm.matches) { addEventListener('scroll', lit, { passive: true }); lit() }
lines.parts.forEach((l, i) => { l.onpointerenter = () => scenes?.touch('parts', i); l.onpointerleave = () => scenes?.touch('parts', -1) })
calm.onchange = () => location.reload()

speak(root.lang)
shine()
// The words and the still picture come first, the scenes when there is time.
const later = window.requestIdleCallback || ((f) => setTimeout(f, 200))
if (document.readyState === 'complete') later(fly)
else addEventListener('load', () => later(fly))
