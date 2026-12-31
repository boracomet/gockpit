// The squirrel of the logo in its plane. All measures come from internal/web/static/logo.svg: one unit here is ten there, its middle is the origin.
import { CircleGeometry, Group, Mesh, MeshBasicMaterial, Shape } from 'three'
import { Kit, LOGO as L, TAU, lerp, loft, rect, ring, slab, sweep, toon } from './kit.js'

export function airframe(p = L, material = toon()) { // the plane alone
  const g = new Group(), k = new Kit(), cuts = [], nose = x => .8 * Math.sqrt(Math.max(0, 1 - ((x - 1.3) / 1.42) ** 2))
  for (let i = 0; i <= 14; i++) { const u = i / 14, x = lerp(-2.72, 1.3, u), belly = Math.sin(Math.min(1, u * 1.12) * Math.PI / 2); cuts.push([x, -.62 - .1 * (1 - u) ** 4, -.86 - 1.31 * belly ** 1.15, .2 + .75 * Math.sin(u * Math.PI / 2) ** 1.1, 2.6]) }
  for (let i = 1; i <= 5; i++) { const x = 1.3 + i * .16, n = nose(x); cuts.push([x, -1.4 + n, -1.4 - n * .97, n * 1.17, 2.5]) }
  const cap = []
  for (let i = 0; i <= 8; i++) { const x = lerp(2.1, 2.7, Math.sin(i / 8 * Math.PI / 2)), n = nose(x); cap.push([x, -1.4 + n, -1.4 - n * .97, n * 1.17, 2.5]) }
  k.add(loft(cuts), p.body).add(loft(cap), p.wing)
  k.add(ring(1, .11, TAU, 48), p.wing, [.5, -.68, 0], [Math.PI / 2, 0, 0], [1.02, .8, 1]) // the rim of the seat
  const wing = new Shape(); wing.moveTo(-.95, 0); wing.lineTo(1, 0); wing.lineTo(.55, 1.75); wing.quadraticCurveTo(.45, 2.05, .15, 2.05); wing.lineTo(-.4, 2.05); wing.quadraticCurveTo(-.68, 2.05, -.74, 1.75); wing.closePath()
  for (const s of [1, -1]) k.add(slab(wing, .2, .09), p.wing, [.3, -1.42, s * .62], [Math.PI / 2 * s + .13 * s, 0, 0], [1, 1, 1])
  const fin = new Shape(); fin.moveTo(-.55, 0); fin.lineTo(.42, 0); fin.quadraticCurveTo(-.02, .62, -.18, .88); fin.quadraticCurveTo(-.27, 1, -.45, 1); fin.lineTo(-.95, 1); fin.closePath()
  k.add(slab(fin, .17, .07), p.wing, [-2.12, -.78, 0])
  const small = new Shape(); small.moveTo(-.4, 0); small.lineTo(.35, 0); small.lineTo(.1, .8); small.quadraticCurveTo(.04, .92, -.1, .92); small.lineTo(-.3, .92); small.closePath()
  for (const s of [1, -1]) k.add(slab(small, .14, .06), p.wing, [-2.3, -.86, s * .16], [Math.PI / 2 * s, 0, 0])
  g.add(k.mesh(material))

  const prop = new Group(), b = new Kit()
  b.ball(p.hub || p.fur || p.body, [0, 0, 0], [.27, .25, .25])
  const blade = new Shape(); blade.moveTo(-.05, 0); blade.quadraticCurveTo(-.24, .5, -.02, 1.06); blade.quadraticCurveTo(.2, .5, .08, 0)
  for (let i = 0; i < 2; i++) b.add(slab(blade, .07, .025, 8), p.steel || L.steel, [0, 0, 0], [i * Math.PI, Math.PI / 2 + .35, 0])
  const blur = new Mesh(new CircleGeometry(1.04, 40), new MeshBasicMaterial({ color: p.steel || L.steel, transparent: true, opacity: .13, depthWrite: false, side: 2 }))
  blur.rotation.y = Math.PI / 2; prop.add(b.mesh(material), blur); prop.position.set(2.78, -1.4, 0); g.add(prop)
  return { g, prop }
}

export function pilot() {
  const m = toon(), { g, prop } = airframe(L, m), t = new Kit(), h = new Kit(), head = new Group()
  // the tail: a thick curl that rises behind the seat
  const line = [[-.1, -.85, 0], [-.85, -.5, 0], [-1.58, .1, 0], [-2.02, .9, 0], [-2.02, 1.7, 0], [-1.6, 2.22, 0], [-1.02, 2.3, 0], [-.66, 2.1, 0]]
  t.add(sweep(line, [.5, .66, .78, .82, .76, .62, .54, .46], { steps: 72, around: 28, flat: .8 }), L.tail)
  t.add(sweep([[-1.3, 2.5, .42], [-1.85, 2.36, .56], [-2.24, 1.85, .62], [-2.36, 1.1, .64], [-2.02, .35, .66], [-1.45, -.18, .6]], [.12, .15, .16, .16, .15, .12], { steps: 44, around: 12 }), L.fur)
  const tail = t.mesh(m); g.add(tail)

  // the head looks along +z, as in the logo
  h.ball(L.fur, [0, 0, 0], [1.28, 1.19, 1.14], 0, 1)
  for (const s of [1, -1]) {
    const ear = new Shape(), q = (x, y) => [s * x * .11, -y * .11]
    ear.moveTo(...q(9.8, -3.2)); ear.bezierCurveTo(...q(12.2, -8), ...q(11.8, -13.5), ...q(9.6, -15.6)); ear.bezierCurveTo(...q(6.4, -14.6), ...q(4.3, -11.5), ...q(3.6, -7.4)); ear.closePath()
    h.add(slab(ear, .42, .16, 10), L.tail, [0, 0, -.12], [-.06, 0, 0])
    h.ball(L.cream, [s * .33, -.52, .8], [.5, .5, .46], 0, 1) // cheeks
    h.ball(L.ink, [s * .57, .13, .955], [.225, .235, .13], [-.1, s * .5, 0]).ball(L.white, [s * .57 + .07, .215, 1.075], [.055, .055, .03], [0, s * .5, 0])
  }
  h.ball(L.cream, [0, -.82, .72], [.52, .3, .42])
  const nose = new Shape(); nose.moveTo(-.17, .13); nose.lineTo(.17, .13); nose.quadraticCurveTo(.23, .12, .19, .06); nose.lineTo(.06, -.12); nose.quadraticCurveTo(0, -.18, -.06, -.12); nose.lineTo(-.19, .06); nose.quadraticCurveTo(-.23, .12, -.17, .13)
  h.add(slab(nose, .16, .06), L.ink, [0, -.38, 1.22], [-.12, 0, 0])
  h.add(slab(rect(.27, .31, .05), .1, .03), L.white, [0, -.8, 1.17], [.1, 0, 0])
  // goggles on the forehead and their strap
  const tilt = -.72, frame = s => [s * .43, .8, .82]
  for (const s of [1, -1]) {
    const r = [], n = 32
    for (let i = 0; i < n; i++) { const a = i / n * TAU, c = Math.cos(a), d = Math.sin(a), e = 1.35; r.push([.35 * Math.sign(c) * Math.abs(c) ** (1 / e), .26 * Math.sign(d) * Math.abs(d) ** (1 / e), 0]) }
    h.add(sweep(r, [.085, .085], { steps: 48, around: 10, closed: true }), L.ink, frame(s), [tilt, s * .3, 0])
    h.add(slab(rect(.66, .48, .2), .1, .04), L.lens, frame(s), [tilt, s * .3, 0])
  }
  h.box(.2, .1, .1, L.ink, [0, .82, .93], [tilt, 0, 0], .04)
  const band = []
  for (let i = 0; i < 40; i++) { const a = i / 40 * TAU, y = .34 + .42 * Math.cos(a), q = Math.sqrt(1 - (y / 1.19) ** 2) * 1.015; band.push([Math.sin(a) * 1.28 * q, y, Math.cos(a) * 1.14 * q]) }
  h.add(sweep(band, [.075, .075], { steps: 80, around: 8, closed: true, flat: 1 }), L.ink)
  head.add(h.mesh(m)); head.position.set(.62, .5, 0); g.add(head)
  return { g, prop, head, tail }
}
