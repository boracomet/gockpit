// The stage: one drawing context for all scenes. A scene is built when it comes near, drawn only while it can be seen, and copied
// into the canvas of its place on the page.
import { WebGLRenderer } from 'three'
import { flight } from './flight.js'
import { shelf } from './shelf.js'
import { weight } from './weight.js'
import { share } from './share.js'
import { clamp, mobile } from './kit.js'

export const make = { flight, shelf, weight, share }
export function painter() {
  const r = new WebGLRenderer({ antialias: true, alpha: true, powerPreference: 'low-power' })
  r.setPixelRatio(1); r.shadowMap.enabled = true; r.setClearColor(0, 0)
  return r
}
export const narrow = matchMedia('(max-width: 899px)') // the opening is laid out differently there
export function aim(s, w, h, small = narrow.matches) { s.camera.aspect = w / h; s.frame(w, h, small); s.camera.updateProjectionMatrix() }

// places: elements with data-scene. It returns { theme(dark), stop() }.
export function start(places, dark) {
  const small = matchMedia('(max-width: 760px), (pointer: coarse)').matches; mobile.v = small
  const r = painter(), gl = r.domElement, look = { x: 0, y: 0 }, aimAt = { x: 0, y: 0 }
  let ratio = Math.min(devicePixelRatio || 1, small ? 1.75 : 2), last = 0, id = 0, slow = 0, off = false, flat = false, calm = 0
  const all = places.map(el => ({ el, name: el.dataset.scene, canvas: el.querySelector('canvas'), near: false, seen: false, s: null, t: 0, q: null, w: 0, h: 0 }))

  const far = new IntersectionObserver(list => { for (const e of list) { const o = all.find(x => x.el == e.target); o.near = e.isIntersecting; if (o.near) build(o) } }, { rootMargin: '70% 0px' })
  const eye = new IntersectionObserver(list => { for (const e of list) { const o = all.find(x => x.el == e.target); if (o.seen && !e.isIntersecting && o.q !== null) { o.q = goal(o); tell(o) } o.seen = e.isIntersecting } wake() }) // out of sight it finishes at once
  const size = new ResizeObserver(() => { for (const o of all) o.w = 0; wake() })
  const point = e => { if (e.pointerType == 'mouse') { aimAt.x = e.clientX / innerWidth * 2 - 1; aimAt.y = e.clientY / innerHeight * 2 - 1 } }

  async function build(o) {
    if (o.s || off) return
    const s = o.s = make[o.name](dark); fit(o); s.update(0, 0, look)
    await r.compileAsync(s.scene, s.camera).catch(() => {})
    if (o.s == s) { s.ready = true; wake() }
  }
  function fit(o) {
    const b = o.el.getBoundingClientRect(), w = Math.max(2, Math.round(b.width * ratio)), h = Math.max(2, Math.round(b.height * ratio))
    if (o.w == w && o.h == h) return
    o.w = w; o.h = h; o.canvas.width = w; o.canvas.height = h; aim(o.s, w, h)
    if (gl.width < w || gl.height < h) r.setSize(Math.max(gl.width, w), Math.max(gl.height, h), false)
  }
  function goal(o) { // 0: just coming in at the bottom, 1: in the middle. For the opening: how far it has gone away
    const b = o.el.getBoundingClientRect(), v = innerHeight
    return o.name == 'flight' ? clamp(-b.top / (b.height * .9)) : clamp((v * .88 - b.top) / (v * .33 + b.height / 2))
  }
  function tell(o) { const n = o.s?.count?.(o.q); if (n !== undefined && n != o.n) { o.n = n; o.el.dispatchEvent(new CustomEvent('count', { detail: n })) } }
  function draw(now) {
    id = 0
    const seen = all.filter(o => o.seen && o.s?.ready)
    if (!seen.length || off) { last = 0; return }
    id = requestAnimationFrame(draw)
    if (last && now - last < 10) return // 120 pictures a second would only cost battery
    const gap = last ? now - last : 16, dt = Math.min(gap, 50) / 1000; last = now
    look.x += (aimAt.x - look.x) * Math.min(1, dt * 3); look.y += (aimAt.y - look.y) * Math.min(1, dt * 3)
    for (const o of seen) {
      fit(o); o.t += dt
      const g = goal(o); o.q = o.q === null ? (o.name == 'flight' ? g : 0) : o.q + clamp(g - o.q, -dt * (o.name == 'flight' ? 3 : .62), dt * (o.name == 'flight' ? 3 : .62))
      o.s.update(o.t, o.q, look); if (flat) o.s.scene.sun.castShadow = false
      r.setViewport(0, 0, o.w, o.h); r.setScissor(0, 0, o.w, o.h); r.setScissorTest(true); r.render(o.s.scene, o.s.camera)
      const c = o.canvas.getContext('2d'); c.clearRect(0, 0, o.w, o.h); c.drawImage(gl, 0, gl.height - o.h, o.w, o.h, 0, 0, o.w, o.h)
      if (!o.live) { o.live = true; o.el.classList.add('live') }
      tell(o)
    }
    // a slow device gets fewer pixels, then no shadows
    if (gap < 200 && calm++ > 30) { slow = slow * .95 + gap * .05; if (calm > 80 && slow > 21) { calm = 0; slow = 16; if (ratio > 1) { ratio = Math.max(1, ratio * .8) } else flat = true } }
  }
  const wake = () => { if (!id && !off) id = requestAnimationFrame(draw) }
  const lost = e => { e.preventDefault(); for (const o of all) { o.live = false; o.el.classList.remove('live') } }
  gl.addEventListener('webglcontextlost', lost); addEventListener('pointermove', point, { passive: true })
  for (const o of all) { far.observe(o.el); eye.observe(o.el); size.observe(o.el) }

  const drop = o => { o.s?.scene.traverse(x => { x.geometry?.dispose(); x.material?.dispose(); x.shadow?.dispose?.() }); o.s = null; o.w = 0 }
  return {
    theme(d) { if (d == dark) return; dark = d; for (const o of all) { drop(o); if (o.near) build(o) } },
    stop() { off = true; cancelAnimationFrame(id); far.disconnect(); eye.disconnect(); size.disconnect(); removeEventListener('pointermove', point); for (const o of all) { drop(o); o.el.classList.remove('live') } r.dispose(); r.forceContextLoss() },
  }
}
