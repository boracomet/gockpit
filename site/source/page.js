const root = document.documentElement, $ = s => document.querySelector(s), $$ = s => [...document.querySelectorAll(s)]
const keep = (k, v) => { try { v === null ? localStorage.removeItem('gockpit-' + k) : localStorage.setItem('gockpit-' + k, v) } catch {} }
const kept = k => { try { return localStorage.getItem('gockpit-' + k) } catch { return null } }
const night = matchMedia('(prefers-color-scheme: dark)'), calm = matchMedia('(prefers-reduced-motion: reduce)')
let stage = null, paused = kept('still') == '1'

// ---- language
const TITLE = { en: document.title, tr: 'Gockpit: uzman olmadan kendi sunucunuzu yönetin' }
function speak(l) {
  root.lang = l; document.title = TITLE[l]
  for (const e of $$('[data-en]')) e.setAttribute(e.dataset.on, e.dataset[l])
  for (const b of $$('[data-lang]')) b.setAttribute('aria-pressed', b.dataset.lang == l)
}
for (const b of $$('button[data-lang]')) b.onclick = () => { speak(b.dataset.lang); keep('lang', b.dataset.lang) }
for (const a of $$('a[data-lang]')) a.onclick = () => keep('lang', a.dataset.lang) // a page for each language, as on gockpit.com
if ($('button[data-lang]')) speak(root.lang)

// ---- light: follows the system until somebody chooses otherwise
function shine(t) { root.dataset.theme = t; $('#theme').setAttribute('aria-pressed', t == 'dark'); stage?.theme(t == 'dark') }
$('#theme').onclick = () => { const t = root.dataset.theme == 'dark' ? 'light' : 'dark'; keep('theme', t == (night.matches ? 'dark' : 'light') ? null : t); shine(t) }
night.addEventListener('change', () => { if (!kept('theme')) shine(night.matches ? 'dark' : 'light') })
shine(root.dataset.theme)

// ---- film: the file is asked for only after a click
const play = $('.play')
if (play) play.onclick = e => {
  e.preventDefault()
  const v = document.createElement('video'); v.src = play.href; v.poster = play.querySelector('img').src; v.controls = v.autoplay = v.playsInline = true
  v.setAttribute('aria-labelledby', 'film-h'); play.replaceWith(v); v.focus()
}

// ---- the line that installs it
const copy = $('.copy')
if (copy && navigator.clipboard) {
  copy.hidden = false; const before = copy.innerHTML
  copy.onclick = async () => { try { await navigator.clipboard.writeText($('#cmd').textContent); copy.textContent = copy.dataset.done || copy.dataset[root.lang]; setTimeout(() => { copy.innerHTML = before }, 1600) } catch {} }
}

// ---- the still picture of a scene is loaded when it comes near
const near = new IntersectionObserver(l => { for (const e of l) if (e.isIntersecting) { e.target.classList.add('near'); near.unobserve(e.target) } }, { rootMargin: '500px 0px' })
for (const e of $$('.scene')) near.observe(e)

// ---- scenes: the pictures are there first, three.js comes after the page has loaded, and only where it can run and is wanted
const able = () => { try { const g = document.createElement('canvas').getContext('webgl2', { failIfMajorPerformanceCaveat: true }); g?.getExtension('WEBGL_lose_context')?.loseContext(); return !!g } catch { return false } }
const motion = $('#motion')
let can
async function move() {
  can ??= !navigator.connection?.saveData && able()
  motion.hidden = calm.matches || !can; motion.classList.toggle('paused', paused)
  if (calm.matches || paused || !can) { stage?.stop(); stage = null; return }
  if (stage) return
  try { const { start } = await import('./scenes.js'); if (!stage && !paused && !calm.matches) stage = start($$('[data-scene]'), root.dataset.theme == 'dark') } catch (e) { motion.hidden = true; $$('.live').forEach(x => x.classList.remove('live')) }
}
motion.onclick = () => { paused = !paused; keep('still', paused ? '1' : null); move() }
calm.addEventListener('change', move)
$('.shelf').addEventListener('count', e => $$('.six > div').forEach((d, i) => d.classList.toggle('in', i < e.detail)))
const later = () => 'requestIdleCallback' in window ? requestIdleCallback(move, { timeout: 1200 }) : setTimeout(move, 200)
document.readyState == 'complete' ? later() : addEventListener('load', later)
