// What sits on one server: six things that come together in one place. k says how many of them have arrived (0 to 6).
import { PerspectiveCamera } from 'three'
import {
  Color, ConeGeometry, CylinderGeometry, Group, Mesh, TorusGeometry, BoxGeometry, alive, bake, ball, blade, box, clamp, colour, ease, flat, lerp, mesh, near, pilot, pole, stage, v,
} from './kit.js'

const website = () => { // a window of a browser
  const g = new Group()
  g.add(box('paper', 1.36, 1.06, 0.16, 0.1, 0, 0, 0), box('blueDeep', 1.36, 0.27, 0.18, 0.09, 0, 0.4, 0))
  for (let i = 0; i < 3; i++) g.add(ball(flat(['fur', 'cream', 'lens'][i]), -0.54 + i * 0.13, 0.4, 0.09, [0.042, 0.042, 0.03], 10))
  g.add(box('fur', 0.5, 0.44, 0.06, 0.05, -0.33, -0.05, 0.09), box('line', 0.46, 0.07, 0.04, 0.02, 0.3, 0.1, 0.09), box('line', 0.46, 0.07, 0.04, 0.02, 0.3, -0.05, 0.09), box('line', 0.3, 0.07, 0.04, 0.02, 0.22, -0.2, 0.09), box('blue', 0.34, 0.12, 0.06, 0.05, -0.41, -0.39, 0.09))
  return g
}
const database = () => { // discs on top of each other
  const g = new Group()
  for (let i = 0; i < 3; i++) {
    const y = -0.4 + i * 0.4
    g.add(pole('blue', 0.54, 0.3, 0, y, 0, 36), pole('lens', 0.5, 0.05, 0, y + 0.15, 0, 36), ball(flat('lampB'), 0.2, y, 0.51, [0.05, 0.05, 0.03], 8))
  }
  return g
}
const letter = () => {
  const g = new Group(), flap = blade('leafA', [[-0.68, 0.46], [0.68, 0.46], [0, -0.16]], 0.08, 0.1)
  flap.rotation.x = -Math.PI / 2; flap.position.z = 0.1; flap.receiveShadow = false
  g.add(box('paper', 1.36, 0.98, 0.16, 0.09, 0, 0, 0), flap, ball('fur', 0, -0.06, 0.15, [0.13, 0.13, 0.06], 16))
  return g
}
const signpost = () => {
  const g = new Group()
  g.add(pole('shellC', 0.065, 1.36, 0, -0.03, 0, 12), ball('shellC', 0, 0.68, 0, [0.1, 0.1, 0.1], 12), mesh(new CylinderGeometry(0.3, 0.34, 0.09, 24), 'shellC', 0, -0.68, 0))
  const arrow = (role, y, s, turn) => {
    const a = blade(role, [[-0.5, -0.16], [0.44, -0.16], [0.68, 0], [0.44, 0.16], [-0.5, 0.16]], 0.1, 0.05), h = new Group()
    a.rotation.x = -Math.PI / 2; h.add(a); h.position.set(0, y, 0.09); h.rotation.y = turn; h.scale.x = s
    return h
  }
  g.add(arrow('fur', 0.4, 1, 0.14), arrow('blue', 0.0, -1, 0.14))
  return g
}
const lock = () => {
  const g = new Group(), bow = mesh(new TorusGeometry(0.3, 0.085, 12, 28, Math.PI), 'steel', 0, 0.22, 0)
  g.add(bow, pole('steel', 0.085, 0.2, -0.3, 0.14, 0, 12), pole('steel', 0.085, 0.2, 0.3, 0.14, 0, 12), box('fur', 1, 0.76, 0.34, 0.14, 0, -0.26, 0), ball('ink', 0, -0.2, 0.17, [0.1, 0.1, 0.04], 16), box('ink', 0.075, 0.24, 0.04, 0.03, 0, -0.34, 0.17))
  return g
}
const chest = () => { // a box, and an arrow that goes back
  const g = new Group(), ring = mesh(new TorusGeometry(0.2, 0.045, 10, 28, Math.PI * 1.55), 'white', 0, -0.2, 0.44)
  ring.rotation.z = 0.5
  const tip = mesh(new ConeGeometry(0.11, 0.18, 14), 'white', 0.2 * Math.cos(0.5), -0.2 + 0.2 * Math.sin(0.5), 0.44); tip.rotation.z = Math.PI + 0.5
  g.add(box('blueDeep', 1.16, 0.84, 0.84, 0.08, 0, -0.2, 0), box('blue', 1.32, 0.3, 0.98, 0.09, 0, 0.32, 0), ring, tip)
  return g
}

const W = 6.6, H = 5.1, D = 1.7, EDGE = 0.4 // the edge of a shelf is high enough for the name of what stands on it
export function parts() {
  const scene = stage(8, 1536), camera = new PerspectiveCamera(26, 1, 1, 80), house = new Group()
  const wall = 0.2, cw = (W - wall * 4) / 3, foot = 0.78, ch = (H - foot - EDGE - wall) / 2
  house.add(box('shell', W, foot, D, 0.14, 0, foot / 2, 0), box('shell', W, wall, D, 0.09, 0, H - wall / 2, 0), box('shell', W, EDGE, D - 0.04, 0.05, 0, foot + ch + EDGE / 2, 0), box('shell', W, H, wall, 0.09, 0, H / 2, -D / 2 + wall / 2))
  for (let i = 0; i < 4; i++) house.add(box('shell', wall, H, D - (i % 3 ? 0.06 : 0), 0.09, -W / 2 + wall / 2 + i * (cw + wall), H / 2, 0))
  house.add(mesh(new BoxGeometry(1.5, 0.09, 0.04), 'slot', -W / 2 + 1.1, 0.21, D / 2))
  for (let i = 0; i < 3; i++) { const l = ball(flat(i === 2 ? 'lampB' : 'lampA'), W / 2 - 0.4 - i * 0.22, 0.21, D / 2 + 0.01, [0.055, 0.055, 0.03], 10); house.add(l) }
  scene.add(bake(house))

  const things = [website, database, letter, signpost, lock, chest].map((make, i) => {
    const g = new Group(); g.add(bake(make())); scene.add(g)
    const x = (i % 3 - 1) * (cw + wall), y = foot + (i < 3 ? ch + EDGE : 0) + ch * 0.48
    const back = new Mesh(new BoxGeometry(cw - 0.02, ch, 0.03), flat('empty').clone()); back.position.set(x, foot + (i < 3 ? ch + EDGE : 0) + ch / 2, -D / 2 + wall + 0.03)
    back.receiveShadow = false; scene.add(back)
    return { g, back, home: v(x, y, 0.22), sign: v(x, y - ch * 0.48 - EDGE / 2, D / 2), away: v(), k: 0, lift: 0 }
  })
  const p = pilot(); p.g.scale.setScalar(0.6); scene.add(p.g)
  const from = new Color(), to = new Color(), was = v()
  let touched = -1
  return {
    scene, camera,
    labels: things.map((x) => ({ at: v(), of: x })),
    size(w, h) {
      camera.aspect = w / h
      const dist = Math.max(23, 19.5 / Math.min(1, w / h))
      camera.position.set(dist * 0.2, 4 + dist * 0.17, dist * 0.96); camera.lookAt(0, 4.4, 0); camera.updateProjectionMatrix()
      const half = Math.tan(13 * Math.PI / 180) * dist, side = half * camera.aspect
      things.forEach((x, i) => { // where they wait: a wide ring in front of the server
        const a = [2.75, 2.2, 0.5, 3.6, 4.75, 5.9][i]
        x.away.set(Math.cos(a) * Math.min(side * 0.74, 4.9), 3.5 + Math.sin(a) * half * 0.46, 3)
      })
    },
    touch(i) { touched = i },
    draw(t, dt, k) {
      things.forEach((x, i) => {
        x.k = near(x.k, k > i ? 1 : 0, 3.6, dt); x.lift = near(x.lift, touched === i ? 1 : 0, 9, dt)
        const e = ease(x.k), free = 1 - e
        was.lerpVectors(x.away, x.home, e); was.y += Math.sin(t * 0.9 + i * 1.7) * 0.16 * free; was.z += Math.sin(e * Math.PI) * 1.4 + x.lift * 0.7
        x.g.position.copy(was)
        x.g.rotation.set(Math.sin(t * 0.7 + i) * 0.12 * free, 0.1 + Math.sin(t * 0.5 + i * 2) * 0.45 * free + x.lift * 0.35 * Math.sin(t * 2), Math.sin(t * 0.6 + i * 3) * 0.1 * free)
        x.g.scale.setScalar(lerp(0.8, 0.98, e) + x.lift * 0.08)
        from.set(colour('empty')); to.set(colour(i % 2 ? 'nookB' : 'nookA')); x.back.material.color.copy(from).lerp(to, clamp(e * 1.6 - 0.6))
      })
      const n = clamp(k / 6)
      p.g.position.set(-0.2 + Math.sin(t * 0.5) * 0.4, 6.95 + Math.sin(t * 0.9) * 0.12 - ease(n) * 0.35, 0.2)
      p.g.rotation.set(0.18, -0.3, 0.09 + 0.03 * Math.sin(t * 0.7)); alive(p, t, dt)
    },
    mark(l) { l.show = ease(clamp(l.of.k * 2 - 1)); return l.at.copy(l.of.sign) },
  }
}
