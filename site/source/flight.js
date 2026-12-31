// Opening: the squirrel flies over a small, slowly turning world on which servers stand like houses.
import { BufferAttribute, BufferGeometry, CircleGeometry, Color, Fog, Group, Mesh, MeshBasicMaterial } from 'three'
import { Kit, TAU, colours, lens, lerp, pill, plain, rack, smooth, stage, toon } from './kit.js'
import { pilot } from './pilot.js'

const R = 70, SECTOR = TAU / 16, TOP = -5.15, FRONT = 3.6, BACK = -20 // the pattern of the ground repeats every sector, so the world can turn for ever
const rise = (a, z) => { const n = a * 16, far = smooth((-z - 3) / 13); return .16 * Math.sin(n * 2 + z * .7) * smooth((FRONT - z) / 3) + far * (1.05 + 1.2 * Math.sin(n + 1.2 - z * .16) + .7 * Math.sin(n * 3 + .4 + z * .12)) }
const on = (a, z, up = 0) => { const r = R + rise(a, z) + up; return [Math.sin(a) * r, Math.cos(a) * r, z] }

export function flight(dark) {
  const c = colours(dark), s = stage(c, { at: [-9, 17, 13], reach: 15, far: 60 }), world = new Group(), m = toon()
  s.fog = new Fog(c.haze, 27, 62); world.position.y = TOP - R; s.add(world)

  // the ground
  const at = [], co = [], ix = [], A = 180, Z = 34, from = -SECTOR * 2.25, to = SECTOR * 1.25
  const [front, dune, hill, back] = [c.ground, c.dune, c.hill, c.far].map(h => new Color(h))
  for (let i = 0; i <= A; i++) for (let j = 0; j <= Z; j++) {
    const a = lerp(from, to, i / A), z = lerp(FRONT, BACK, (j / Z) ** 1.25), n = a * 16, q = front.clone().lerp(dune, .75 * smooth(.5 + .5 * Math.sin(n + z * .35)) * smooth((FRONT - z) / 1.5)).lerp(hill, smooth((-z - 4) / 6)).lerp(back, smooth((-z - 11) / 7))
    at.push(...on(a, z)); co.push(q.r, q.g, q.b)
    if (i < A && j < Z) { const p = i * (Z + 1) + j; ix.push(p, p + Z + 1, p + 1, p + 1, p + Z + 1, p + Z + 2) }
  }
  const g = new BufferGeometry(); g.setAttribute('position', new BufferAttribute(new Float32Array(at), 3)); g.setAttribute('color', new BufferAttribute(new Float32Array(co), 3)); g.setIndex(ix); g.computeVertexNormals()
  const land = new Mesh(g, m); land.receiveShadow = true; world.add(land)
  // its front has the colour of the page below, so the world carries the next section
  const rim = new Mesh(new CircleGeometry(R + .02, 256, Math.PI / 2 - .45, .9), new MeshBasicMaterial({ color: c.ground, fog: false })); rim.position.set(0, TOP - R, FRONT); s.add(rim)

  // what stands on it: angle in parts of a sector, depth, size
  const things = new Kit(), leds = new Kit()
  const stand = (u, z, draw) => { for (let i = -3; i < 2; i++) { const a = (u + i) * SECTOR; if (a < from || a > to) continue; const k = new Kit(), l = new Kit(); draw(k, l); const [x, y] = on(a, z, -.06); for (const [from, to] of [[k, things], [l, leds]]) if (from.parts.length) to.add(from.join(), null, [x, y, z], [0, 0, -a]) } }
  const server = (u, z, w, h, colour, turn = 0, d = .95) => stand(u, z, (k, l) => rack(k, l, c, { at: [0, 0, 0], w, h, d, colour, side: turn }))
  const tree = (u, z, size, i) => stand(u, z, k => { k.rod(.07 * size, .7 * size, c.bark, [0, .3 * size, 0], 0, .07 * size, 8); i % 2 ? k.ball(c.tree[i], [0, 1.12 * size, 0], [.5 * size, .72 * size, .5 * size]) : k.ball(c.tree[i], [0, .95 * size, 0], [.56 * size, .54 * size, .56 * size]).ball(c.tree[i], [.12 * size, 1.42 * size, 0], [.36 * size, .36 * size, .36 * size]) })
  server(.1, 0, 1, 1.75, c.shell, .25); server(.142, -.5, .95, 1.1, c.blue, .25); tree(.185, .5, .8, 0); tree(.055, .9, .72, 3)
  server(.33, .4, 1.05, 1.35, c.apricot, -.2); server(.375, -.6, 1, 2.3, c.shell, -.2); tree(.42, .7, .9, 2); tree(.29, 1.3, .6, 1)
  tree(.53, 1.5, .66, 0); tree(.56, .4, 1, 1); server(.62, .1, 1.05, 1.9, c.deep, .1); server(.665, -.6, 1, 1.2, c.shell, .1)
  tree(.76, 1, .75, 3); server(.83, .5, 1, 1.45, c.shell, -.3); server(.875, -.2, .95, .95, c.blue, -.3); tree(.94, .7, .95, 0); tree(.98, 1.7, .6, 2)
  for (const [u, z, i, n] of [[.05, -6, 2, 1.3], [.22, -7, 0, 1.2], [.3, -9.5, 3, 1.5], [.47, -6.5, 1, 1.4], [.7, -8, 2, 1.5], [.78, -6, 0, 1.1], [.9, -9, 3, 1.6]]) tree(u, z, n, i)
  for (const [u, z, h, q] of [[.15, -7.5, 2.3, c.blue], [.39, -8, 2.9, c.shell], [.55, -9, 2.2, c.apricot], [.63, -7, 1.8, c.shell], [.86, -7.6, 2.6, c.blue]]) server(u, z, 1.35, h, q, .15, 1.2)
  world.add(things.mesh(m), leds.mesh(plain(), 0))

  // sun or moon, flat clouds
  const sun = new Mesh(new CircleGeometry(dark ? 1.25 : 5.3, 64), new MeshBasicMaterial({ color: c.sun, fog: false, transparent: true, opacity: dark ? .92 : .62 })); s.add(sun)
  const clouds = new Group(), ck = [[-15, 5.6, -9, 1], [-3, 7.2, -13, .8], [10.5, 6.6, -8, 1.1], [19, 3.6, -12, 1.2], [-22, 2.6, -14, 1]]
  for (const [x, y, z, n] of ck) { const k = new Kit(); k.add(pill(.36, 3.2), c.cloud, [0, 0, 0], [0, 0, Math.PI / 2], [n, n, n * .8]).add(pill(.33, 1.7), c.cloud, [.55 * n, .5 * n, 0], [0, 0, Math.PI / 2], [n, n, n * .8]); const q = k.mesh(new MeshBasicMaterial({ vertexColors: true, fog: false }), 0); q.position.set(x, y, z); clouds.add(q) }
  s.add(clouds)

  const p = pilot(), hold = new Group(); hold.add(p.g); s.add(hold)
  const cam = lens([0, 1.7, 30], [0, 0, 0], 24.5)
  let ox = 0, oy = 0, big = 1
  return {
    scene: s, camera: cam,
    frame(w, h, narrow) { if (!narrow) { ox = 5.3; oy = .55; big = 1.06 } else { ox = .25; oy = .75; big = 1.2 } sun.position.set(dark ? ox + (narrow ? 3 : 8.4) : ox + .4, dark ? 6.6 : oy + 1.1, dark ? -16 : -21); if (!dark) sun.scale.setScalar(narrow ? .9 : 1) },
    update(t, q, look) { // q: how far the opening has been scrolled away
      world.rotation.z = (t * .011) % SECTOR
      p.prop.rotation.x = t * 17
      clouds.children.forEach((o, i) => { o.position.x = ((ck[i][0] - t * (.16 + i * .02) + 26) % 52 + 52) % 52 - 26 })
      const up = smooth(q)
      hold.position.set(ox + up * 3.5 + Math.sin(t * .5) * .1, oy + up * 3.1 + Math.sin(t * .9) * .16, up * 1.5); hold.scale.setScalar(big)
      p.g.rotation.set(Math.sin(t * .7) * .035 - look.y * .04, -.42 - look.x * .1 + up * .25, .13 + Math.sin(t * .9 + 1.1) * .028 + up * .22)
      p.head.rotation.set(look.y * .14 + Math.sin(t * .6) * .02, .36 + look.x * .3 - up * .3, Math.sin(t * .45) * .03)
      p.tail.rotation.z = Math.sin(t * 1.1) * .03
    },
  }
}
