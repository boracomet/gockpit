// Who shares a server: every customer has a box, and its size is the limit. A reseller has a bigger box with boxes in it.
// k goes from 0 to 4: customers, a full box, a reseller, more servers.
import { PerspectiveCamera } from 'three'
import { BoxGeometry, Group, Mesh, alive, bake, ball, bar, box, clamp, clay, ease, flat, glass, lerp, luck, mesh, near, pilot, shade, stage, v } from './kit.js'

function deck(w, d) { // a server that lies flat, so that something can stand on it
  const g = new Group()
  g.add(box('shell', w, 0.9, d, 0.16, 0, -0.45, 0))
  for (let i = 0; i < Math.floor(w / 1.5); i++) {
    const x = -w / 2 + 0.95 + i * 1.45
    const s = mesh(new BoxGeometry(1.15, 0.3, 0.05), 'slot', x, -0.47, d / 2 + 0.01); s.castShadow = false
    const l = ball(flat(i % 3 === 1 ? 'lampB' : 'lampA'), x + 0.4, -0.47, d / 2 + 0.05, [0.06, 0.06, 0.03], 10); l.castShadow = false
    g.add(s, l)
  }
  return bake(g)
}
function share(w, h, d, role, edge = 'line') { // a box of glass with a rim, and what is in it
  const g = new Group(), rim = new Group(), r = 0.045
  for (const s of [-1, 1]) {
    rim.add(bar(edge, w + r * 2, r * 2, r * 2, 0, h, s * d / 2), bar(edge, r * 2, r * 2, d + r * 2, s * w / 2, h, 0), bar(edge, w + r * 2, r * 2, r * 2, 0, r, s * d / 2), bar(edge, r * 2, r * 2, d + r * 2, s * w / 2, r, 0))
    for (const q of [-1, 1]) rim.add(bar(edge, r * 2, h, r * 2, s * w / 2, h / 2, q * d / 2))
  }
  const pane = new Mesh(new BoxGeometry(w, h, d), glass('lens')); pane.position.y = h / 2; pane.renderOrder = 2
  g.add(bake(rim), pane)
  let fill = null
  if (role) {
    fill = new Mesh(new BoxGeometry(w - 0.14, 1, d - 0.14), clay(role)); fill.castShadow = true; fill.receiveShadow = true
    g.add(fill)
  }
  const out = { g, h, level: 0.02, set(x) { this.level = x; if (fill) { fill.scale.y = Math.max(0.02, x) * (h - 0.06); fill.position.y = fill.scale.y / 2 + 0.03 } }, fill }
  out.set(0.02)
  return out
}

export function people() {
  const scene = stage(15, 2048), camera = new PerspectiveCamera(22, 1, 1, 160)
  const floor = new Mesh(new BoxGeometry(90, 0.01, 60), shade); floor.position.y = -0.92; floor.receiveShadow = true
  scene.add(floor)
  const one = new Group(); one.add(deck(11, 4.4)); scene.add(one)

  const boxes = [[-4.3, 2.1, 0.55, 'blue'], [-2.1, 1.7, 0.62, 'fur'], [0.1, 2.5, 0.38, 'leafC']].map(([x, h, level, role], i) => {
    const s = share(1.55, h, 1.9, role); s.g.position.set(x, 0, 0); s.want = level; s.i = i; one.add(s.g)
    return s
  })
  const shop = new Group(), big = share(3.2, 2.9, 3.3, null, 'fur')
  shop.add(big.g, box('sand', 3.1, 0.12, 3.2, 0.05, 0, 0.09, 0))
  const small = [[-0.78, -0.78, 1.5, 0.5, 'blue'], [0.78, -0.78, 1.9, 0.42, 'leafC'], [-0.78, 0.78, 1.1, 0.66, 'leafA'], [0.78, 0.78, 1.35, 0.3, 'blue']].map(([x, z, h, level, role]) => {
    const s = share(1.15, h, 1.15, role); s.g.position.set(x, 0.15, z); s.want = level; shop.add(s.g)
    return s
  })
  shop.position.set(3.35, 0, 0); one.add(shop)

  const next = luck(3)
  const more = [[-7.9, -8], [7.2, -9.4]].map(([x, z], j) => {
    const g = new Group(); g.add(deck(6.6, 4))
    for (let i = 0; i < 3; i++) { const s = share(1.5, 1.4 + next() * 1.2, 1.8, ['fur', 'leafC', 'blue'][(i + j) % 3]); s.set(0.3 + next() * 0.4); s.g.position.set((i - 1) * 2, 0, 0); g.add(s.g) }
    g.userData = { x, z, k: 0 }; scene.add(g)
    return g
  })
  const p = pilot(); p.g.scale.setScalar(0.8); scene.add(p.g)
  const ends = [v(0, 0.2, -1.5), v(-7.9, 0.2, -8), v(7.2, 0.2, -9.4)] // dots from the plane to every server
  const dots = ends.map(() => Array.from({ length: 13 }, () => { const m = ball(flat('lampB'), 0, 0, 0, [0.085, 0.085, 0.085], 8); m.castShadow = false; scene.add(m); return m }))
  let full = 0, res = 0, far = 0, first = 0, wide = 1
  const labels = [{ id: 'one' }, { id: 'full' }, { id: 'reseller' }, { id: 'servers' }].map((l) => ({ ...l, at: v(), show: 0 }))
  const spot = v()
  return {
    scene, camera, labels,
    size(w, h) { camera.aspect = w / h; wide = w / h },
    draw(t, dt, k) {
      first = near(first, k > 0 ? 1 : 0, 3, dt); full = near(full, k > 1 ? 1 : 0, 2.6, dt); res = near(res, k > 2 ? 1 : 0, 3.2, dt); far = near(far, k > 3 ? 1 : 0, 2.4, dt)
      for (const s of boxes) {
        const come = ease(clamp(first * 1.5 - s.i * 0.2)), life = 0.035 * Math.sin(t * 0.9 + s.i * 2)
        s.g.scale.setScalar(Math.max(0.001, come)); s.set(come * (s.i === 1 ? lerp(s.want + life, 0.995, ease(full)) : s.want + life))
      }
      shop.position.y = (1 - ease(res)) * 7; shop.scale.setScalar(Math.max(0.001, ease(clamp(res * 3)))); shop.visible = res > 0.01
      small.forEach((s, i) => s.set(s.want + 0.03 * Math.sin(t * 0.8 + i * 1.6)))
      const f = ease(far)
      more.forEach((g, i) => { g.visible = far > 0.01; g.position.set(g.userData.x + (i ? 1 : -1) * (1 - f) * 12, 0, g.userData.z) })
      const reach = lerp(1, 1.8, f), dist = 32 * reach * Math.max(1, 1.05 / wide)
      camera.position.set(dist * 0.2, dist * 0.42 + 1, dist * 0.86); camera.lookAt(lerp(0, 0.9, f), lerp(3, 4.4, f), lerp(0, -4, f)); camera.updateProjectionMatrix()
      p.g.position.set(lerp(-0.8, 0, f) + Math.sin(t * 0.45) * 0.7, lerp(6, 9.4, f) + Math.sin(t * 0.85) * 0.18, lerp(-1.6, -3.5, f)); p.g.scale.setScalar(lerp(0.7, 1.1, f))
      p.g.rotation.set(0.2, -0.3 + 0.08 * Math.sin(t * 0.4), 0.08 + 0.03 * Math.sin(t * 0.7)); alive(p, t, dt)
      dots.forEach((row, i) => row.forEach((m, j) => { // small lights run from the plane to the servers
        const q = ((j + t * 0.9) % row.length) / row.length, a = p.g.position
        m.visible = f > 0.02; spot.lerpVectors(v(a.x, a.y - 1.4, a.z), ends[i], q); m.position.copy(spot); m.scale.setScalar((i ? 0.12 : 0.1) * f * Math.sin(q * Math.PI) ** 0.4)
      }))
      labels[0].at.set(-4.3, 2.1, 0); labels[0].show = first * (1 - full)
      labels[1].at.set(-2.1, 1.7, 0); labels[1].show = full * (1 - far)
      labels[2].at.set(3.35, 2.9, 0); labels[2].show = res * (1 - far)
      labels[3].at.copy(p.g.position).add(v(0.4, 4.1, 0)); labels[3].show = far
    },
    mark: (l) => l.at,
  }
}
