// The scenes of the page. They share one WebGL context: it draws whatever is in sight and hands the picture to the plain
// canvas of that place. Nothing runs while no scene is in sight or the page is in the background.
import { paint, renderer, v } from './kit.js'
import { hero } from './hero.js'
import { parts } from './parts.js'
import { people } from './people.js'
import { memory } from './memory.js'

const MAKE = { hero, parts, people, memory }
const MAX = 2.6e6 // more pixels than this look the same and only cost

// place moves the words that belong to a scene to where their thing is in the picture.
function place(s, w, h, labels) {
  const p = v()
  ;(s.labels || []).forEach((l, i) => {
    const el = labels[i]
    p.copy(s.mark(l)).project(s.camera)
    const x = (p.x + 1) / 2, y = (1 - p.y) / 2
    if (!el) return
    el.style.transform = `translate(${(x * w).toFixed(1)}px, ${(y * h).toFixed(1)}px)`
    el.style.opacity = l.show < 0.06 ? 0 : Math.min(1, l.show).toFixed(2)
  })
}

export function start({ slots, dark, still, narrow, lost }) {
  let gl
  try { gl = renderer() } catch { lost(); return null }
  const out = gl.domElement
  let quality = 1, frames = 0, spent = 0, last = 0, time = 0, running = false, idle = 0, dead = false
  const pointer = { x: 0, y: 0 }
  out.addEventListener('webglcontextlost', (e) => { e.preventDefault(); dead = true; lost() })
  paint(dark)

  const live = slots.map((s) => ({ ...s, seen: false, ctx: s.canvas.getContext('2d'), w: 0, h: 0, made: null, first: true, k: -1 }))
  const make = async (s) => { // a scene is built shortly before it comes into sight
    if (s.making) return
    s.making = true
    const made = MAKE[s.name](narrow())
    made.scene.userData.light(); measure(s, made)
    try { await gl.compileAsync(made.scene, made.camera) } catch { /* it is compiled with the first picture then */ }
    s.made = made; s.making = false; wake()
  }
  function measure(s, made = s.made) {
    const w = s.canvas.clientWidth, h = s.canvas.clientHeight
    if (!w || !h) return
    const fine = Math.min(devicePixelRatio || 1, 2, Math.sqrt(MAX / (w * h))) * quality
    s.w = w; s.h = h; s.pw = Math.round(w * fine); s.ph = Math.round(h * fine)
    if (s.canvas.width !== s.pw || s.canvas.height !== s.ph) { s.canvas.width = s.pw; s.canvas.height = s.ph }
    made?.size(w, h)
    if (s.made && 'narrow' in s.made && s.made.narrow !== narrow()) make(s) // the window became narrow or wide
  }
  function show(s, t, dt) {
    const { made } = s
    if (out.width < s.pw || out.height < s.ph) gl.setSize(Math.max(out.width, s.pw), Math.max(out.height, s.ph), false)
    made.point?.(pointer.x, pointer.y)
    made.draw(t, dt, s.progress())
    gl.setViewport(0, 0, s.pw, s.ph); gl.setScissor(0, 0, s.pw, s.ph); gl.setScissorTest(true)
    gl.render(made.scene, made.camera)
    s.ctx.clearRect(0, 0, s.pw, s.ph)
    s.ctx.drawImage(out, 0, out.height - s.ph, s.pw, s.ph, 0, 0, s.pw, s.ph)
    place(made, s.w, s.h, s.labels)
    if (s.first) { s.first = false; s.box.classList.add('live') }
  }
  function frame(now) {
    if (!running) return
    const gap = now - last; last = now
    const dt = Math.min(0.05, gap / 1000)
    if (!still()) { time += dt; idle = 0 } else idle += dt
    let any = false
    for (const s of live) if (s.seen && s.made) { any = true; show(s, time, dt) }
    // a slow graphics card gets fewer pixels instead of fewer pictures
    if (any && gap < 200) { frames++; spent += gap }
    if (frames === 50) {
      if (spent / frames > 21 && quality > 0.5) { quality *= 0.8; live.forEach((s) => measure(s)) }
      frames = spent = 0
    }
    if (!any || dead || document.hidden || idle > 1.6) { running = false; return }
    requestAnimationFrame(frame)
  }
  function wake() {
    idle = 0
    if (running || dead || document.hidden) return
    running = true; last = performance.now(); requestAnimationFrame(frame)
  }

  const soon = new IntersectionObserver((list) => list.forEach((e) => { if (e.isIntersecting) { make(live.find((s) => s.box === e.target)); soon.unobserve(e.target) } }), { rootMargin: '110% 0px' })
  const sight = new IntersectionObserver((list) => { list.forEach((e) => { live.find((s) => s.box === e.target).seen = e.isIntersecting }); wake() })
  const sizes = new ResizeObserver(() => { live.forEach((s) => measure(s)); wake() })
  for (const s of live) { soon.observe(s.box); sight.observe(s.box); sizes.observe(s.canvas) }
  addEventListener('scroll', wake, { passive: true }); document.addEventListener('visibilitychange', wake)
  addEventListener('pointermove', (e) => { if (e.pointerType === 'mouse') { pointer.x = (e.clientX / innerWidth) * 2 - 1; pointer.y = (e.clientY / innerHeight) * 2 - 1 } }, { passive: true })
  return {
    wake,
    theme(d) { paint(d); live.forEach((s) => s.made?.scene.userData.light()); wake() },
    touch(name, i) { live.find((s) => s.name === name)?.made?.touch?.(i); wake() },
    info: () => ({ quality, frames: gl.info.render.frame, scenes: live.filter((s) => s.made).map((s) => s.name), triangles: gl.info.render.triangles, calls: gl.info.render.calls }),
  }
}

// picture draws one scene as a still, for tools/stills.mjs. It answers with the places of the words, in percent.
export function picture(canvas, name, w, h, dark, k, narrow, at = 4) {
  const gl = renderer(), s = MAKE[name](narrow), c = canvas.getContext('2d'), fine = canvas.width / w
  paint(dark); s.scene.userData.light(); gl.setSize(w * fine, h * fine, false); s.size(w, h)
  for (let i = 0; i < 600; i++) s.draw(at + i / 60 - 10, 1 / 60, k)
  gl.render(s.scene, s.camera); c.clearRect(0, 0, canvas.width, canvas.height); c.drawImage(gl.domElement, 0, 0); gl.dispose()
  return (s.labels || []).map((l) => { const p = s.mark(l).clone().project(s.camera); return [(p.x + 1) * 50, (1 - p.y) * 50].map((x) => +x.toFixed(2)) })
}
