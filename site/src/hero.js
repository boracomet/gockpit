// The opening: the pilot flies over a small round world of servers. The world turns, the plane stays in the picture.
import { CircleGeometry, PerspectiveCamera } from 'three'
import { Group, Mesh, CapsuleGeometry, SphereGeometry, alive, bake, clamp, flat, luck, mesh, near, pilot, server, shade, stage, tree, v } from './kit.js'

export function hero(narrow) {
  const R = narrow ? 26 : 84, pieces = Math.round(Math.PI * 2 * R / 60), arc = (Math.PI * 2) / pieces // the way around is one piece of land, repeated
  const scene = stage(15, 2048), camera = new PerspectiveCamera(24, 1, 1, 120)
  const world = new Group(), things = new Group(), next = luck(7)

  // put stands something on the ground, a is the way around the world and b the distance to the side
  const put = (o, a, b) => {
    const up = v(Math.sin(a) * Math.cos(b / R), Math.cos(a) * Math.cos(b / R), Math.sin(b / R))
    o.position.copy(up).multiplyScalar(R - 0.05)
    o.quaternion.setFromUnitVectors(v(0, 1, 0), up)
    things.add(o)
  }
  const leaves = ['leafA', 'leafB', 'leafC', 'leafD', 'leafA', 'leafC'], shells = ['shell', 'shellB', 'shell', 'shellC']
  for (let i = 0; i < 12; i++) {
    const a = ((i + 0.5) / 12) * arc, one = 1 / R
    if (i % 2 === 0) { // a small village of servers
      const n = i % 4 ? 2 : 3
      for (let k = 0; k < n; k++) put(server(1.25, 1.35 + next() * 1.5, 1.1, shells[(i / 2 + k) % 4]), a + (k - (n - 1) / 2) * 1.63 * one, (k % 2) * 0.85)
      put(tree(leaves[i % 6], 0.7 + next() * 0.3, next()), a + (n / 2 + 0.25) * 1.6 * one, 0.5 + next() * 1.2)
    } else {
      for (let k = 0; k < 5; k++) put(tree(leaves[Math.floor(next() * 6)], 0.75 + next() * 0.65, next() + 0.25), a + ((k - 2) * 0.72 + (next() - 0.5) * 0.5) * one, -3.4 + next() * 4.8)
      for (let k = 0; k < 3; k++) { // fields: flat round patches that run into each other
        const f = new Mesh(new SphereGeometry(R + 0.01 + k * 0.004, 40, 3, 0, Math.PI * 2, 0, (0.84 + next() * 1.1) * one), flat(i % 4 === 1 ? 'sand' : 'groundB'))
        put(f, a + (next() - 0.5) * 2.9 * one, -1 + next() * 4.8); f.position.set(0, 0, 0); f.castShadow = false
      }
    }
  }
  const land = bake(things)
  for (let i = 0; i < pieces; i++) { const l = land.clone(); l.rotation.z = -i * arc; world.add(l) }
  // Only the top of the world is ever seen. It is round and turns, so the ground itself can stand still.
  const top = () => new SphereGeometry(R, 120, 40, 0, Math.PI * 2, 0, Math.min(1.2, 46 / R))
  const earth = new Mesh(top(), flat('ground')), shadow = new Mesh(top(), shade)
  shadow.scale.setScalar(1 + 0.03 / R); shadow.receiveShadow = true
  scene.add(world, earth, shadow)

  const sun = mesh(new CircleGeometry(5.4, 72), flat('sun')); sun.castShadow = sun.receiveShadow = false
  scene.add(sun)
  const winds = [0, 1, 2, 3].map((i) => {
    const m = mesh(new CapsuleGeometry(0.1 + 0.03 * (i % 2), 2.4 + i * 0.7, 6, 14), flat('wind'))
    m.rotation.z = Math.PI / 2; m.castShadow = false
    m.userData = { y: [4.6, 1.5, 6.4, 3.1][i], z: [-5, 1.5, -8, -3][i], speed: [2.6, 4.2, 1.7, 3.1][i], at: i * 9 }
    scene.add(m)
    return m
  })

  const p = pilot(), fly = new Group()
  fly.add(p.g); scene.add(fly)
  const mouse = { x: 0, y: 0 }, wide = !narrow // on a narrow screen the words stand above the picture, on a wide one beside the plane
  let px = 0, py = 0, seen = 0
  return {
    scene, camera, narrow,
    size(w, h) {
      camera.aspect = w / h
      camera.position.set(0, 4.2, 35); camera.lookAt(0, wide ? 3.9 : 3.5, 0); camera.updateProjectionMatrix()
      const half = Math.tan((24 / 2) * Math.PI / 180) * 35 * camera.aspect
      const x = wide ? half * 0.44 : 0
      fly.userData.home = v(x, wide ? 4.9 : 4.5, 2)
      fly.scale.setScalar(wide ? clamp(half / 12.5, 0.8, 1.14) : clamp(half / 5.1, 0.7, 1.2))
      for (const g of [world, earth, shadow]) g.position.set(x * 0.5, -R - (wide ? 1.45 : 0.7), -3)
      sun.position.set(x * 1.485 - 0.5, 5.9, -14)
      scene.userData.sun.target.position.set(x, 0, 0); scene.userData.sun.position.set(x - 7, 17, 13)
    },
    point(x, y) { mouse.x = x; mouse.y = y },
    draw(t, dt, scroll) {
      world.rotation.z = 0.35 + (t * 0.7) / R
      px = near(px, mouse.x, 2.5, dt); py = near(py, mouse.y, 2.5, dt); seen = near(seen, scroll, 5, dt)
      const home = fly.userData.home
      fly.position.set(home.x + Math.sin(t * 0.43) * 0.35 + px * 0.5 + seen * 5, home.y + Math.sin(t * 0.8) * 0.22 - py * 0.35 - seen * 1.2, home.z)
      fly.rotation.set(0.2 + 0.05 * Math.sin(t * 0.6) + py * 0.1, -0.34 + px * 0.12, 0.11 + 0.045 * Math.cos(t * 0.8) - py * 0.06 - seen * 0.22)
      alive(p, t, dt)
      for (const w of winds) { const u = w.userData; const k = ((t * u.speed + u.at) % 24) / 24; w.position.set(home.x + 9 - k * (wide ? 13.5 : 18), u.y, u.z); w.scale.y = Math.max(0.001, Math.sin(k * Math.PI)) ** 0.5 }
    },
  }
}
