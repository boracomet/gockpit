// Memory as weight: every brick stands for 256 MB, and each plane carries what its panel needs.
import { Group } from 'three'
import { Kit, clamp, colours, lens, lerp, part, smooth, stage, toon, v } from './kit.js'
import { airframe, pilot } from './pilot.js'

const BW = .98, BH = .7, BD = 1, GAP = .07, ROPE = 1, PLANE = .66
export function weight(dark) {
  const c = colours(dark), s = stage(c, { at: [-5, 10, 11], reach: 9.5, far: 34 }), m = toon()
  const grey = dark ? { body: '#8294ab', wing: '#5c6c81', hub: '#94a3b6', steel: '#94a3b6' } : { body: '#c0d0e3', wing: '#93a9c2', hub: '#a9bbd0', steel: '#93a4b8' }
  const bricks = { full: dark ? '#8fa2b9' : '#a9bdd4', swap: dark ? '#56667a' : '#e4ecf5', ours: c.apricot, own: dark ? '#6f9fd6' : '#3a6ea5' }
  // [bricks of memory, bricks of swap, bricks in the 512 MB of the test]
  const loads = [{ n: 8, swap: 0 }, { n: 4, swap: 4 }, { n: 2, swap: 0, ours: true }]
  const st = loads.map((l, i) => {
    const g = new Group(), p = l.ours ? pilot() : airframe(grey, m), fly = new Group(), k = new Kit(), total = l.n + l.swap
    fly.add(p.g); g.add(fly); s.add(g)
    if (!l.ours) { const d = new Kit(); d.ball(dark ? '#93a7bd' : '#dfe8f2', [.5, -.5, 0], [1, .62, .7], 0, 1); p.g.add(d.mesh(m)) } // an empty seat under glass
    const low = -ROPE - 4 * (BH + GAP) - .14, wide = BW * 2 + GAP + .3
    k.box(wide, .13, BD + .3, c.slate, [0, low, 0], 0, .05)
    for (const x of [-1, 1]) for (const z of [-1, 1]) { const a = v(x * (wide / 2 - .08), low, z * (BD / 2 + .08)), b = v(x * .5, 0, z * .22), d = b.clone().sub(a), len = d.length(); k.rod(.022, len, c.line, a.clone().add(b).multiplyScalar(.5).toArray(), [Math.asin(d.z / len), 0, -Math.atan2(d.x, d.y)], .022, 8) }
    const hang = new Group(); hang.add(k.mesh(m)); hang.position.y = -1.15; fly.add(hang)
    const list = []
    for (let b = 0; b < total; b++) {
      const q = new Kit(), swap = b >= l.n
      if (l.ours && b == 0) { const part = 58 / 256; q.box(BW * part - .02, BH, BD, bricks.own, [-BW / 2 + BW * part / 2 - .01, 0, 0], 0, .05).box(BW * (1 - part) - .02, BH, BD, bricks.ours, [BW * part / 2 + .01, 0, 0], 0, .07) }
      else q.box(BW, BH, BD, l.ours ? bricks.ours : swap ? bricks.swap : bricks.full, [0, 0, 0], 0, .07)
      const o = q.mesh(m); o.position.x = (b % 2 - .5) * (BW + GAP); o.rest = low + .08 + BH / 2 + Math.floor(b / 2) * (BH + GAP); hang.add(o); list.push(o)
    }
    return { g, fly, p, hang, list, total, l }
  })
  const cam = lens([0, 1.6, 40], [0, .02, 0], 11.9)
  return {
    scene: s, camera: cam,
    frame(w, h) { const col = 8.36 * w / h / 3, size = clamp(col / 4.4, .4, 1); st.forEach((x, i) => { x.g.position.x = (i - 1) * col; x.g.scale.setScalar(size) }); },
    update(t, q, look) {
      st.forEach((x, i) => {
        let load = 0
        x.list.forEach((o, b) => { const a = .1 + b * .075, u = part(q, a, a + .16); o.visible = u > 0; o.position.y = o.rest + (1 - smooth(u)) * .9; o.scale.setScalar(lerp(.7, 1, smooth(u * 2))); load += smooth((u - .5) * 2) })
        const sag = load / 8, light = 1 - x.total / 10
        x.fly.position.y = 2.3 - sag * .6 + Math.sin(t * (.6 + light * .5) + i * 2) * (.04 + light * .1); x.fly.rotation.y = x.l.ours ? -.28 + look.x * .1 : -.32
        x.p.g.rotation.z = .06 + sag * .1 + Math.sin(t * .8 + i) * .015; x.p.g.scale.setScalar(PLANE); x.p.prop.rotation.x = t * 16 + i
        x.hang.rotation.z = Math.sin(t * (1.1 - x.total * .05) + i) * (.012 + light * .02)
        if (x.p.head) { x.p.head.rotation.y = .22 + look.x * .25; x.p.head.rotation.x = look.y * .12 + .05 }
      })
    },
  }
}
