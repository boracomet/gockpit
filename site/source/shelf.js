// Six things a website needs fly into one cabinet and stay there, each on its own shelf.
import { Color, CylinderGeometry, Group, Mesh, MeshBasicMaterial, Shape } from 'three'
import { Kit, TAU, clamp, colours, lens, lerp, part, ring, slab, smooth, stage, toon } from './kit.js'

const parts = {
  site(k, c) { // a page in a browser
    k.box(1.3, 1, .16, c.shell, [0, 0, 0], 0, .06).box(1.3, .24, .17, c.blue, [0, .38, 0], 0, .06)
    for (let i = 0; i < 3; i++) k.ball(c.shell, [-.5 + i * .13, .38, .09], .038)
    k.box(.46, .42, .05, c.apricot, [-.33, -.13, .08], 0, .02)
    for (let i = 0; i < 3; i++) k.box(i == 2 ? .34 : .52, .075, .04, c.pale, [i == 2 ? .19 : .28, .03 - i * .17, .08], 0, .015)
  },
  data(k, c) { for (let i = 0; i < 3; i++) { const y = -.36 + i * .36; k.rod(.52, .27, i == 1 ? c.sand : c.apricot, [0, y, 0], 0, .52, 40).add(ring(.5, .035, TAU, 40), c.shell, [0, y + .15, 0], [Math.PI / 2, 0, 0]) } },
  mail(k, c) {
    k.box(1.3, .88, .16, c.shell, [0, 0, 0], 0, .05)
    const f = new Shape(); f.moveTo(-.6, .4); f.lineTo(.6, .4); f.lineTo(.06, -.08); f.quadraticCurveTo(0, -.13, -.06, -.08); f.closePath()
    k.add(slab(f, .1, .035), c.pale, [0, 0, .08]).ball(c.apricot, [0, -.08, .14], [.11, .11, .05])
  },
  sign(k, c) { // a signpost
    k.rod(.055, 1.35, c.bark, [0, -.02, 0]).ball(c.bark, [0, .68, 0], .08)
    const a = new Shape(); a.moveTo(-.5, -.14); a.lineTo(.36, -.14); a.lineTo(.54, 0); a.lineTo(.36, .14); a.lineTo(-.5, .14); a.closePath()
    k.add(slab(a, .11, .035), c.blue, [.08, .42, .07], [0, .1, 0]).add(slab(a, .11, .035), c.apricot, [-.08, .02, .07], [0, Math.PI - .12, 0]).rod(.26, .08, c.sand, [0, -.68, 0])
  },
  lock(k, c) {
    k.box(.94, .78, .34, c.apricot, [0, -.2, 0], 0, .12).add(ring(.29, .075, Math.PI), c.slate, [0, .28, 0]).rod(.075, .16, c.slate, [.29, .21, 0]).rod(.075, .16, c.slate, [-.29, .21, 0])
    k.rod(.1, .06, c.slate, [0, -.13, .17], [Math.PI / 2, 0, 0]).box(.075, .22, .06, c.slate, [0, -.27, .17], 0, .02)
  },
  copy(k, c) { // a box with a lid
    k.box(1.1, .66, .74, c.blue, [0, -.18, 0], 0, .05).box(1.22, .26, .84, c.pale, [0, .28, 0], 0, .05).box(.36, .1, .04, c.shell, [0, -.08, .37], 0, .02)
  },
}
const ORDER = ['site', 'data', 'mail', 'sign', 'lock', 'copy'], W = 1.62, H = 1.5, D = 1.35

export function shelf(dark) {
  const c = colours(dark), s = stage(c, { at: [-5, 9, 9], reach: 6.5, far: 32 }), m = toon(), all = new Group(), k = new Kit(), body = dark ? '#44648c' : '#8fb3de', inside = dark ? '#57493e' : '#fdf0e0'
  s.add(all)
  const w = W * 2 + .42, h = H * 3 + .56, slot = i => [(i % 2 - .5) * (W + .14), (1 - Math.floor(i / 2)) * (H + .14), 0]
  const back = new Kit(); back.box(w, h, .16, inside, [0, 0, -D / 2], 0, .05); all.add(back.mesh(m, 1))
  for (const x of [-1, 0, 1]) k.box(.14, h, D, body, [x * (W + .14), 0, 0], 0, .05)
  for (const y of [-1.5, -.5, .5, 1.5]) k.box(w, .14, D, body, [0, y * (H + .14), 0], 0, .05)
  k.box(w + .24, .2, D + .24, c.deep, [0, h / 2 + .06, 0], 0, .07).box(w + .24, .24, D + .24, c.deep, [0, -h / 2 - .08, 0], 0, .07)
  for (const x of [-1, 1]) k.rod(.1, .26, c.slate, [x * w * .4, -h / 2 - .3, 0])
  all.add(k.mesh(m))
  const lamps = ORDER.map((_, i) => { const [x, y] = slot(i), l = new Mesh(new CylinderGeometry(.065, .065, .05, 20), new MeshBasicMaterial({ color: c.off })); l.rotation.x = Math.PI / 2; l.position.set(x + W / 2 - .2, y - H / 2 - .07, D / 2 + .02); all.add(l); return l })
  const floor = new Kit(); floor.rod(3.7, .16, dark ? '#2b323b' : '#e9eff6', [0, 0, 0], 0, 3.7, 72); const base = floor.mesh(m, 2); base.position.y = -h / 2 - .5; all.add(base)

  const from = [[-3.35, 2.25, .3], [3.5, 2.05, .9], [-3.3, .2, 1], [3.75, -.1, 1.5], [-2.55, -1.9, 2.6], [3.3, -2.25, 2.3]], tint = new Color(c.led), dim = new Color(c.off)
  const things = ORDER.map(n => { const q = new Kit(); parts[n](q, c); const g = q.mesh(m); all.add(g); return g })
  all.rotation.y = -.3
  const cam = lens([0, 1.7, 25], [0, -.12, 0], 19)
  let near = 1
  return {
    scene: s, camera: cam,
    frame(w, h) { near = clamp(w / h / 1.06, .7, 1); cam.fov = 19 / Math.min(1, near + .06) },
    update(t, q, look) {
      all.rotation.y = -.3 + look.x * .1 + Math.sin(t * .3) * .02; all.rotation.x = look.y * .03
      things.forEach((g, i) => {
        const a = .04 + i * .125, u = part(q, a, a + .3), go = smooth(u / .74), push = smooth((u - .66) / .34), [x, y, z] = from[i], [sx, sy] = slot(i), free = 1 - go
        g.position.set(lerp(x * lerp(.9, 1, near), sx, go), lerp(y, sy - .05, go) + Math.sin(go * Math.PI) * .35 + Math.sin(t * .8 + i * 1.7) * .09 * free, lerp(lerp(z, D / 2 + 1.1, go), -.02, push))
        g.rotation.set(Math.sin(t * .6 + i) * .08 * free, (i % 2 ? -.35 : .5) * free + Math.sin(t * .5 + i * 2) * .14 * free, Math.sin(t * .7 + i * 3) * .06 * free); g.scale.setScalar(lerp(1.14, .88, go))
        lamps[i].material.color.copy(dim).lerp(tint, smooth((u - .9) / .1)); lamps[i].scale.setScalar(1 + .5 * Math.sin(Math.PI * part(q, a + .28, a + .38)))
      })
    },
    count: q => ORDER.filter((_, i) => q >= .04 + i * .125 + .28).length,
  }
}
