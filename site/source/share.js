// One server becomes several. On each stand resellers' trays and customers' glass boxes, filled up to their own limit and never above.
import { BoxGeometry, Group, Mesh, MeshBasicMaterial, MeshToonMaterial, PlaneGeometry, ShadowMaterial } from 'three'
import { Kit, clamp, colours, lens, lerp, part, plain, rbox, smooth, spring, stage, toon, v } from './kit.js'

const B = .82, HIGH = 1.05
export function share(dark) {
  const c = colours(dark), s = stage(c, { at: [-6, 13, 8], reach: 9, far: 34 }), m = toon(), all = new Group(); s.add(all)
  const glass = new MeshToonMaterial({ color: c.glass, transparent: true, opacity: dark ? .26 : .42, depthWrite: false }), pulse = new MeshBasicMaterial({ color: c.led })
  const kinds = [{ at: [0, 0, 1.15], levels: [.55, .3, .8, 1, .42, .66] }, { at: [-3.7, 0, -3], levels: [.35, .7, .2, .5, .9, .4] }, { at: [3.7, 0, -3], levels: [.6, .25, 1, .4, .3, .75] }]
  const servers = kinds.map((n, i) => {
    const g = new Group(), k = new Kit(), leds = new Kit()
    k.box(5, .95, 2.75, i == 0 ? c.blue : i == 1 ? c.deep : c.blue, [0, .475, 0], 0, .12)
    for (let j = 0; j < 4; j++) { k.add(new BoxGeometry(.82, .1, .03), c.slate, [-1.75 + j * .98, .62, 1.38]).add(new BoxGeometry(.82, .1, .03), c.slate, [-1.75 + j * .98, .36, 1.38]) }
    for (let j = 0; j < 2; j++) leds.add(new BoxGeometry(.12, .12, .04), j ? c.led : c.shell, [2.12, .62 - j * .26, 1.385])
    // two trays of resellers with two customers each, two customers of the administrator between them
    for (const x of [-1.52, 1.52]) k.box(1.45, .16, 2.3, c.apricot, [x, 1.03, 0], 0, .06)
    g.add(k.mesh(m), leds.mesh(plain(), 0))
    const box = [[-1.52, 1.11, -.55], [-1.52, 1.11, .55], [0, .95, -.55], [0, .95, .55], [1.52, 1.11, -.55], [1.52, 1.11, .55]].map(([x, y, z], j) => {
      const full = n.levels[j] >= 1, f = new Kit(); f.box(B - .12, 1, B - .12, full ? (dark ? '#f0b27a' : '#e2954f') : c.deep, [0, .5, 0], 0, .03)
      const fill = f.mesh(m), w = new Mesh(rbox(B, HIGH, B, .07), glass), rim = new Kit()
      for (const e of [-1, 1]) rim.box(B + .06, .07, .07, c.shell, [0, 0, e * B / 2], 0, .03).box(.07, .07, B + .06, c.shell, [e * B / 2, 0, 0], 0, .03)
      const top = rim.mesh(m, 0)
      w.position.set(x, y + HIGH / 2, z); w.renderOrder = 2; fill.position.set(x, y + .02, z); top.position.set(x, y + HIGH + .02, z); g.add(fill, w, top)
      return { fill, w, top, y, level: n.levels[j] }
    })
    all.add(g); return { g, box, at: n.at }
  })
  // cables to the first server, and what travels on them
  const wires = [[[-2.6, .12, .9], [-3.7, .12, .9], [-3.7, .12, -1.5]], [[2.6, .12, .9], [3.7, .12, .9], [3.7, .12, -1.5]]].map(p => {
    const k = new Kit(), pts = p.map(q => v(...q)), long = [pts[0].distanceTo(pts[1]), pts[1].distanceTo(pts[2])]
    k.box(long[0], .09, .09, c.line, pts[0].clone().lerp(pts[1], .5).toArray(), 0, .03).box(.09, .09, long[1], c.line, pts[1].clone().lerp(pts[2], .5).toArray(), 0, .03).ball(c.line, p[1], .07)
    const w = k.mesh(m, 1), dots = [0, 1].map(() => new Mesh(rbox(.2, .2, .2, .05), pulse)); all.add(w, ...dots); return { w, dots, pts, long }
  })
  const floor = new Mesh(new PlaneGeometry(40, 40), new ShadowMaterial({ color: dark ? '#000000' : '#3a4d66', opacity: dark ? .34 : .2 })); floor.rotation.x = -Math.PI / 2; floor.receiveShadow = true; s.add(floor)
  const cam = lens([0, 13.5, 24], [0, .4, 0], 21)
  let ratio = 1.1
  return {
    scene: s, camera: cam,
    frame(w, h) { ratio = clamp(w / h, .8, 1.5) },
    update(t, q, look) {
      const more = smooth(part(q, .42, .95)), far = lerp(.66, 1.13, more) * Math.max(1, 1.12 / ratio)
      cam.position.set(look.x * .8, 13.5 * far + .3, 24 * far); cam.lookAt(lerp(.1, .3, more), lerp(.9, .3, more), lerp(1.1, -1, more))
      all.rotation.y = -.42 + smooth(q) * .2 + look.x * .05
      servers.forEach((n, i) => {
        const u = i ? smooth(part(q, .4 + i * .1, .74 + i * .1)) : 1, [x, y, z] = n.at
        n.g.position.set(x, y + (1 - u) * 3.2, z); n.g.visible = u > .01; n.g.scale.setScalar(lerp(.2, 1, u))
        n.box.forEach((b, j) => {
          const a = i ? .72 + i * .08 + j * .012 : .02 + j * .05, r = clamp(spring(part(q, a, a + .28)), 0, 1.04), e = smooth(part(q, a, a + .2))
          const l = Math.min(1, b.level * r + (b.level < 1 ? Math.sin(t * .7 + j * 1.9 + i) * .035 * e : 0)) // a full one stops at its lid
          b.fill.scale.set(1, Math.max(.02, l * (HIGH - .06)), 1)
        })
      })
      wires.forEach((w, i) => {
        const u = smooth(part(q, .74 + i * .1, .86 + i * .1)); w.w.visible = u > 0; w.w.scale.setScalar(Math.max(.001, u))
        w.dots.forEach((d, j) => { const z = ((t * .22 + j * .5 + i * .2) % 1) * (w.long[0] + w.long[1]), one = z < w.long[0]; d.visible = u > .95; d.position.copy(one ? w.pts[0] : w.pts[1]).lerp(one ? w.pts[1] : w.pts[2], one ? z / w.long[0] : (z - w.long[0]) / w.long[1]) })
      })
    },
  }
}
