// Memory as weight: every box is 256 MB and all boxes have the same size, so they can be counted.
import { PerspectiveCamera } from 'three'
import { BoxGeometry, Group, Mesh, alive, bake, bar, box, clamp, ease, glass, near, pilot, plane, pole, stage, v } from './kit.js'

const S = 1.42, GAP = 0.13
function cargo(solid, pale, panel) {
  const g = new Group(), rows = Math.ceil((solid + pale) / 2), step = S + GAP, top = -2.1
  const net = new Group()
  for (const s of [-1, 1]) { const r = pole('rope', 0.035, 1.72, s * 0.62, -0.92, 0, 8); r.rotation.z = s * 0.38; net.add(r) }
  net.add(box('steel', S * 2 + GAP + 0.1, 0.14, 0.5, 0.06, 0, top + 0.34, 0))
  for (let i = 0; i < solid + pale; i++) {
    const x = (i % 2 ? 1 : -1) * step / 2, y = top - S / 2 - Math.floor(i / 2) * step + 0.2
    if (i >= solid) {
      const m = new Mesh(new BoxGeometry(S, S, S), glass('swap')); m.position.set(x, y, 0); g.add(m)
      const r = 0.03, h = S / 2
      for (const a of [-1, 1]) for (const b of [-1, 1]) net.add(bar('swap', S, r * 2, r * 2, x, y + a * h, b * h), bar('swap', r * 2, S, r * 2, x + a * h, y, b * h), bar('swap', r * 2, r * 2, S, x + a * h, y + b * h, 0))
    } else if (panel && i === 1) { // the part of the panel itself: 58 of 256
      const part = S * 58 / 256
      net.add(box('weight', S, S - part - 0.03, S, 0.08, x, y - part / 2 - 0.015, 0), box('fur', S, part, S, 0.08, x, y + S / 2 - part / 2, 0))
    } else net.add(box('weight', S, S, S, 0.1, x, y, 0))
  }
  g.add(bake(net))
  g.userData = { rows }
  return g
}

export function memory() {
  const scene = stage(14, 2048), camera = new PerspectiveCamera(16, 1, 10, 160)
  const kinds = [[8, 0, 9.3], [4, 4, 9.7], [2, 0, 10.6]]
  const planes = kinds.map(([solid, pale, y], i) => {
    const who = i === 2 ? pilot() : plane({ body: 'plain', deep: 'plainDeep', hub: 'steel' }), g = new Group(), load = cargo(solid, pale, i === 2)
    load.position.set(0, -0.9, 0); g.add(who.g, load); scene.add(g)
    return { who, g, load, y, k: 0, heavy: (solid + pale) / 8 }
  })
  let gap = 7.2
  const labels = [{ id: 'panel', at: v(), show: 0 }]
  return {
    scene, camera, labels,
    size(w, h) {
      camera.aspect = w / h
      const need = Math.max(14.9 / 2, 21.6 / 2 / camera.aspect), dist = need / Math.tan(8 * Math.PI / 180) + 3
      camera.position.set(0, 7.4 + dist * 0.09, dist); camera.lookAt(0, 7.25, 0); camera.updateProjectionMatrix()
      gap = 2 * Math.tan(8 * Math.PI / 180) * dist * camera.aspect / 3 // so that every plane flies over its own numbers
    },
    draw(t, dt, k) {
      planes.forEach((p, i) => {
        const go = k > 0.05 ? 1 : 0, old = p.k; p.k = near(p.k, go, 1.7 + i * 0.35, dt)
        const e = ease(p.k), slow = 1.1 - p.heavy * 0.5
        p.g.position.set((i - 1) * gap - (1 - e) * 26, p.y + Math.sin(t * slow + i * 2) * (0.2 - p.heavy * 0.1), 0)
        p.g.rotation.set(0.12, -0.26, 0)
        p.who.g.rotation.z = 0.1 - p.heavy * 0.02 + 0.03 * Math.sin(t * slow + i)
        p.load.rotation.z = -clamp((p.k - old) / dt * 0.22, 0, 0.5) + 0.035 * Math.sin(t * (1.5 - p.heavy * 0.6) + i * 2)
        alive(p.who, t, dt)
      })
      const g = planes[2]
      labels[0].at.set(g.g.position.x, g.y - 5.35, 0.6); labels[0].show = clamp(g.k * 4 - 3)
    },
    mark: (l) => l.at,
  }
}
