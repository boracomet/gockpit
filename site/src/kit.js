// What all scenes share: the colours, the soft clay everything is made of, and the squirrel in its plane.
import {
  BufferGeometry, BoxGeometry, CapsuleGeometry, CatmullRomCurve3, Color, ConeGeometry, CylinderGeometry, DirectionalLight, DoubleSide,
  Float32BufferAttribute, Group, HemisphereLight, LatheGeometry, Mesh, MeshBasicMaterial, MeshLambertMaterial, PCFShadowMap, Scene, ShadowMaterial,
  SphereGeometry, SRGBColorSpace, TorusGeometry, TubeGeometry, Vector2, Vector3, WebGLRenderer,
} from 'three'
import { RoundedBoxGeometry } from 'three/examples/jsm/geometries/RoundedBoxGeometry.js'
import { mergeGeometries } from 'three/examples/jsm/utils/BufferGeometryUtils.js'

export const v = (x = 0, y = 0, z = 0) => new Vector3(x, y, z)
export const clamp = (x, a = 0, b = 1) => Math.min(b, Math.max(a, x))
export const lerp = (a, b, k) => a + (b - a) * k
export const ease = (x) => { x = clamp(x); return x * x * (3 - 2 * x) }
// near moves a towards b at the same speed on a slow and on a fast screen.
export const near = (a, b, speed, dt) => a + (b - a) * (1 - Math.exp(-speed * dt))
// luck gives the same "random" numbers on every visit.
export function luck(seed) {
  return () => { seed = (seed + 0x6d2b79f5) | 0; let t = Math.imul(seed ^ (seed >>> 15), 1 | seed); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296 }
}

// ---------- colours: [light theme, dark theme] ----------
const COLOURS = {
  fur: ['#eda762', '#e9a463'], furDeep: ['#d98a43', '#cf823f'], cream: ['#fbe6cc', '#f4dcbd'], ink: ['#2b3037', '#20242a'], white: ['#ffffff', '#f3f5f7'],
  blue: ['#6a9cda', '#6496d6'], blueDeep: ['#4178b2', '#3f75ae'], lens: ['#d5e6f7', '#cfe1f4'], steel: ['#8d99a6', '#8b96a3'],
  ground: ['#e3edf8', '#2c3d52'], groundB: ['#d6e4f3', '#33475f'], sand: ['#fae6cd', '#544a48'], sun: ['#fbe3c6', '#33455d'], nookA: ['#d9e7f6', '#37495f'], nookB: ['#fae6cd', '#584c49'],
  leafA: ['#f1b67c', '#c98a50'], leafB: ['#e79f5b', '#b47440'], leafC: ['#a9c8e8', '#5b80a9'], leafD: ['#c4d9ef', '#48698e'], bark: ['#8c7a6b', '#54483f'],
  shell: ['#fbfcfe', '#6f7d8f'], shellB: ['#cfdff0', '#5f7690'], shellC: ['#5a6675', '#454e5a'], slot: ['#47515e', '#262b32'], inside: ['#dbe7f4', '#36424f'],
  wind: ['#ffffff', '#313842'], empty: ['#bccadb', '#2c333c'], lampA: ['#8fc0f4', '#a9d0fa'], lampB: ['#f2ab66', '#f6bd85'], paper: ['#ffffff', '#dfe6ee'], line: ['#b9c6d4', '#94a3b3'], swap: ['#9fb4cb', '#7d93ab'],
  plain: ['#b3bfcc', '#a2afbd'], plainDeep: ['#93a1b0', '#8492a2'], weight: ['#7487a0', '#8a9cb4'], rope: ['#7c8794', '#97a2af'],
}
const made = {}
let dark = 0
export const colour = (role) => COLOURS[role][dark]
function material(role, make) {
  const key = role + make.name
  if (!made[key]) { made[key] = make(role); made[key].role = role; made[key].color.set(colour(role)) }
  return made[key]
}
const makeClay = () => new MeshLambertMaterial()
const makeFlat = () => new MeshBasicMaterial()
const makeGlass = () => new MeshLambertMaterial({ transparent: true, opacity: 0.3, depthWrite: false, side: DoubleSide })
export const clay = (role) => material(role, makeClay) // takes light and shadow
export const flat = (role) => material(role, makeFlat) // exactly the colour, for lamps and paper
export const glass = (role) => material(role, makeGlass)
export const shade = new ShadowMaterial({ color: '#1f3047', opacity: 0.13 }) // only the shadow, so a floor keeps the exact colour of the page
export function paint(isDark) {
  dark = isDark ? 1 : 0
  shade.opacity = dark ? 0.3 : 0.13
  for (const m of Object.values(made)) m.color.set(colour(m.role))
}
export const isDark = () => dark === 1

// ---------- shapes ----------
export function mesh(geometry, mat, x = 0, y = 0, z = 0, scale) {
  const m = new Mesh(geometry, typeof mat === 'string' ? clay(mat) : mat)
  m.position.set(x, y, z)
  if (scale) m.scale.set(...scale)
  m.castShadow = m.receiveShadow = true
  return m
}
export const ball = (mat, x, y, z, scale, fine = 24) => mesh(new SphereGeometry(1, fine, Math.round(fine * 0.7)), mat, x, y, z, scale)
export const box = (mat, w, h, d, r, x, y, z) => mesh(new RoundedBoxGeometry(w, h, d, 2, Math.min(r, w / 2, h / 2, d / 2)), mat, x, y, z)
export const bar = (mat, w, h, d, x, y, z) => mesh(new BoxGeometry(w, h, d), mat, x, y, z) // too thin for round edges
export const pole = (mat, r, h, x, y, z, fine = 16) => mesh(new CylinderGeometry(r, r, h, fine), mat, x, y, z)
export const tube = (mat, points, r, closed = false, fine = 48) => mesh(new TubeGeometry(new CatmullRomCurve3(points, closed), fine, r, 10, closed), mat)
export { BoxGeometry, CapsuleGeometry, ConeGeometry, CylinderGeometry, SphereGeometry, TorusGeometry, Group, Mesh, Color, Vector3 }

// bake melts everything that never moves on its own into one piece per material, so the graphics card is asked rarely.
export function bake(group) {
  group.updateMatrixWorld(true)
  const back = group.matrixWorld.clone().invert(), by = new Map()
  group.traverse((o) => {
    if (!o.isMesh) return
    const g = (o.geometry.index ? o.geometry.toNonIndexed() : o.geometry.clone()).applyMatrix4(o.matrixWorld).applyMatrix4(back)
    for (const n of Object.keys(g.attributes)) if (n !== 'position' && n !== 'normal') g.deleteAttribute(n)
    const key = o.material.uuid + o.castShadow + o.receiveShadow
    if (!by.has(key)) by.set(key, { mat: o.material, cast: o.castShadow, take: o.receiveShadow, list: [] })
    by.get(key).list.push(g)
  })
  const out = new Group()
  for (const { mat, cast, take, list } of by.values()) {
    const m = new Mesh(mergeGeometries(list), mat)
    m.castShadow = cast; m.receiveShadow = take
    out.add(m)
  }
  return out
}

// loft makes a hull: for every x how high its top is, how low its bottom and how wide it is.
function loft(rows, around = 28, grow = 0) {
  const at = [], index = []
  const curve = (i) => new CatmullRomCurve3(rows.map((r) => v(r[0], r[i], 0)))
  const top = curve(1), low = curve(2), wide = curve(3), n = 40
  for (let i = 0; i <= n; i++) {
    const k = i / n, a = top.getPoint(k), b = low.getPoint(k), w = wide.getPoint(k)
    const mid = a.y - (a.y - b.y) * 0.36
    for (let j = 0; j <= around; j++) {
      const t = (j / around) * Math.PI * 2, s = Math.sin(t), c = Math.cos(t)
      at.push(a.x, mid + (s > 0 ? (a.y - mid) * s ** 0.8 : (mid - b.y) * s) * (1 + grow), Math.sign(c) * Math.abs(c) ** 0.85 * w.y * (1 + grow))
    }
  }
  for (let i = 0; i < n; i++) for (let j = 0; j < around; j++) {
    const p = i * (around + 1) + j, q = p + around + 1
    index.push(p, q, p + 1, q, q + 1, p + 1)
  }
  const g = new BufferGeometry()
  g.setAttribute('position', new Float32BufferAttribute(at, 3)); g.setIndex(index); g.computeVertexNormals()
  return g
}

// blade is a flat board with four corners in x and z, rounded a little: wings and fins.
export function blade(mat, corners, thick, r = 0.16) {
  const soft = []
  corners.forEach((p, i) => { // every corner becomes a small curve
    const a = corners[(i + corners.length - 1) % corners.length], b = corners[(i + 1) % corners.length]
    const from = (q) => { const l = Math.hypot(q[0] - p[0], q[1] - p[1]); return [p[0] + ((q[0] - p[0]) * r) / l, p[1] + ((q[1] - p[1]) * r) / l] }
    const s = from(a), e = from(b)
    for (let k = 0; k <= 5; k++) { const t = k / 5; soft.push([lerp(lerp(s[0], p[0], t), lerp(p[0], e[0], t), t), lerp(lerp(s[1], p[1], t), lerp(p[1], e[1], t), t)]) }
  })
  const mx = soft.reduce((s, p) => s + p[0], 0) / soft.length, mz = soft.reduce((s, p) => s + p[1], 0) / soft.length
  const at = [], index = [], n = soft.length
  const ring = (y, f) => soft.forEach((p) => at.push(mx + (p[0] - mx) * f, y, mz + (p[1] - mz) * f))
  const h = thick / 2
  ring(h, 0.93); ring(h * 0.45, 1); ring(-h * 0.45, 1); ring(-h, 0.93)
  at.push(mx, h, mz, mx, -h, mz)
  for (let l = 0; l < 3; l++) for (let i = 0; i < n; i++) { const a = l * n + i, b = l * n + ((i + 1) % n); index.push(a, b, a + n, b, b + n, a + n) }
  for (let i = 0; i < n; i++) { const j = (i + 1) % n; index.push(n * 4, j, i, n * 4 + 1, 3 * n + i, 3 * n + j) }
  let g = new BufferGeometry()
  g.setAttribute('position', new Float32BufferAttribute(at, 3)); g.setIndex(index)
  const area = soft.reduce((s, p, i) => { const q = soft[(i + 1) % n]; return s + p[0] * q[1] - q[0] * p[1] }, 0)
  if (area < 0) { for (let i = 0; i < index.length; i += 3) [index[i], index[i + 1]] = [index[i + 1], index[i]]; g.setIndex(index) }
  g = g.toNonIndexed(); g.computeVertexNormals()
  return mesh(g, mat)
}

// ---------- the plane, as in the logo ----------
const HULL = [[-2.72, -0.02, -0.2, 0.1], [-2.2, 0, -0.72, 0.32], [-1.3, 0, -1.22, 0.62], [-0.2, 0, -1.5, 0.86], [0.9, 0, -1.55, 0.94], [1.7, -0.03, -1.45, 0.88], [2.15, -0.12, -1.3, 0.76]]
const NOSE = [[2.13, -0.11, -1.31, 0.77], [2.4, -0.24, -1.17, 0.62], [2.6, -0.42, -1, 0.42], [2.69, -0.73, -0.77, 0.03]]
export function plane({ body = 'blue', deep = 'blueDeep', hub = 'fur' } = {}) {
  const g = new Group(), still = new Group(), spin = new Group()
  still.add(mesh(loft(HULL), body), mesh(loft(NOSE, 28, 0.015), deep))
  for (const s of [-1, 1]) {
    const wing = blade(deep, [[-0.85, 0], [1.2, 0], [0.62, s * 2.35], [-0.42, s * 2.35]], 0.22, 0.26)
    wing.position.set(0, -0.62, s * 0.62); wing.rotation.x = s * 0.34 // they hang a little, as in the logo
    const small = blade(deep, [[-2.72, s * 0.1], [-1.75, s * 0.1], [-2.15, s * 1.05], [-2.72, s * 1.05]], 0.13, 0.16)
    small.position.y = -0.2
    still.add(wing, small)
  }
  const fin = blade(deep, [[-3.38, 1.06], [-2.72, 1.06], [-1.72, -0.12], [-2.64, -0.12]], 0.17, 0.16)
  fin.rotation.x = -Math.PI / 2; fin.scale.y = 1
  still.add(fin)
  for (const s of [-1, 1]) { const b = ball('steel', 0, s * 0.56, 0, [0.055, 0.56, 0.15], 16); b.rotation.y = s * 0.5; spin.add(b) }
  spin.add(ball(hub, 0.03, 0, 0, [0.27, 0.25, 0.25], 18))
  spin.position.set(2.78, -0.75, 0)
  const blur = mesh(new CylinderGeometry(1.1, 1.1, 0.02, 40), glass('steel'), 2.78, -0.75, 0); blur.rotation.z = Math.PI / 2; blur.castShadow = blur.receiveShadow = false
  g.add(bake(still), spin, blur)
  return { g, spin }
}

// ---------- the pilot ----------
function brush() { // the tail: a tube that swells and becomes thin again
  const path = new CatmullRomCurve3([v(0.5, -0.1), v(-0.35, -0.12), v(-1.15, 0.08), v(-1.9, 0.6), v(-2.36, 1.45), v(-2.28, 2.35), v(-1.78, 3.02), v(-1.02, 3.2)], false, 'centripetal')
  const n = 60, m = 24, at = [], index = [], thick = (k) => 0.3 + 0.46 * Math.sin(Math.min(1, k * 1.1) * Math.PI * 0.6) - 0.2 * k * k
  const way = (i) => Math.sin((i / n) * Math.PI * 0.5) * 0.35 + (i / n) * 0.65 // closer rings at the round end
  const side = v(0, 0, 1), up = v()
  const spot = (i, a, grow = 1) => {
    const k = way(i), p = path.getPointAt(k), end = k > 0.84 ? Math.sqrt(Math.max(0, 1 - ((k - 0.84) / 0.16) ** 2)) : 1, r = thick(k) * end * grow
    up.crossVectors(side, path.getTangentAt(k)).normalize()
    return p.addScaledVector(up, Math.cos(a) * r).addScaledVector(side, Math.sin(a) * r * lerp(0.7, 0.95, Math.min(1, k * 2)))
  }
  for (let i = 0; i <= n; i++) for (let j = 0; j <= m; j++) { const p = spot(i, (j / m) * Math.PI * 2); at.push(p.x, p.y, p.z) }
  for (let i = 0; i < n; i++) for (let j = 0; j < m; j++) { const a = i * (m + 1) + j, b = a + m + 1; index.push(a, a + 1, b, b, a + 1, b + 1) }
  const g = new BufferGeometry()
  g.setAttribute('position', new Float32BufferAttribute(at, 3)); g.setIndex(index); g.computeVertexNormals()
  const out = new Group()
  out.add(mesh(g, 'furDeep'))
  for (const s of [1, -1]) { // the light stripe of the logo, on both sides
    const pts = []
    for (let i = 18; i <= 46; i += 4) pts.push(spot(i, s * (Math.PI / 2 - 0.12), 0.9))
    const line = mesh(new TubeGeometry(new CatmullRomCurve3(pts), 40, 0.15, 10), 'fur')
    out.add(line, ball('fur', pts[0].x, pts[0].y, pts[0].z, [0.15, 0.15, 0.15], 12), ball('fur', pts.at(-1).x, pts.at(-1).y, pts.at(-1).z, [0.15, 0.15, 0.15], 12))
  }
  return bake(out)
}

function headOf() {
  const g = new Group(), W = 1.3, H = 1.2, D = 1.14
  const on = (x, y, out = 1) => v(x, y, D * Math.sqrt(Math.max(0, 1 - (x / W) ** 2 - (y / H) ** 2)) * out)
  const facing = (m, p) => { m.position.copy(p); m.lookAt(p.x + p.x / W ** 2, p.y + p.y / H ** 2, p.z + p.z / D ** 2); return m }
  g.add(ball('fur', 0, 0, 0, [W, H, D], 40))
  for (const s of [-1, 1]) {
    const ear = mesh(new LatheGeometry(Array.from({ length: 16 }, (_, i) => new Vector2(0.44 * Math.sin(Math.PI * (i / 15) ** 0.62) ** 0.9, (i / 15) * 1.28)), 20), 'furDeep', s * 0.72, 0.58, -0.06, [1, 1, 0.55])
    ear.rotation.z = s * -0.27
    const inner = mesh(ear.geometry, 'cream', s * 0.755, 0.72, 0.1, [0.6, 0.72, 0.36]); inner.rotation.z = s * -0.27
    const eye = facing(ball('ink', 0, 0, 0, [0.215, 0.24, 0.09], 20), on(s * 0.57, 0.08))
    const glint = facing(ball(flat('white'), 0, 0, 0, [0.062, 0.062, 0.03], 10), on(s * 0.57 + 0.07, 0.17, 1.075))
    const cheek = ball('cream', s * 0.33, -0.53, 0.8, [0.47, 0.42, 0.36], 24)
    // goggles, pushed up on the forehead
    const rim = facing(mesh(new TorusGeometry(0.31, 0.095, 12, 32), 'ink', 0, 0, 0, [1.12, 0.86, 1]), on(s * 0.405, 0.7, 1.05))
    const lens = facing(ball('lens', 0, 0, 0, [0.33, 0.25, 0.1], 20), on(s * 0.405, 0.7, 1.04))
    g.add(ear, inner, eye, glint, cheek, rim, lens)
  }
  g.add(ball('cream', 0, -0.76, 0.7, [0.56, 0.4, 0.34], 24))
  const nose = ball('ink', 0, -0.27, 1.18, [0.2, 0.15, 0.12], 18), at = nose.geometry.attributes.position
  for (let i = 0; i < at.count; i++) if (at.getY(i) < 0) at.setX(i, at.getX(i) * (1 + at.getY(i) * 0.75)) // three corners, the point below
  const tooth = box('white', 0.3, 0.34, 0.12, 0.06, 0, -0.82, 1.06)
  tooth.rotation.x = 0.12
  const strap = []
  for (let i = 0; i < 40; i++) { const a = (i / 40) * Math.PI * 2, lift = 0.33 + 0.24 * Math.cos(a), r = Math.sqrt(1 - lift * lift); strap.push(v(Math.sin(a) * r * W * 1.015, lift * H, Math.cos(a) * r * D * 1.015)) }
  g.add(nose, tooth, tube('ink', strap, 0.085, true, 64), box('ink', 0.2, 0.1, 0.1, 0.05, 0, 0.74, 1.0))
  return bake(g)
}

// pilot is the whole figure of the logo. Turn .head and .tail and let .spin run, the rest stays as it is.
export function pilot() {
  const { g, spin } = plane(), head = new Group(), tail = new Group()
  head.add(headOf()); head.position.set(0.72, 1.02, 0.02); head.rotation.y = 0.32
  tail.add(brush()); tail.position.set(-0.25, 0.12, 0)
  const rim = mesh(new TorusGeometry(1, 0.11, 10, 40), 'blueDeep', 0.6, 0.0, 0, [0.98, 0.78, 0.8]); rim.rotation.x = Math.PI / 2
  const seat = ball('furDeep', 0.55, 0.04, 0, [0.8, 0.4, 0.55], 20)
  g.add(bake(new Group().add(rim, seat)), head, tail)
  return { g, spin, head, tail }
}
// alive is the small movement of a pilot in the wind.
export function alive(p, t, dt = 0.016) {
  p.spin.rotation.x += dt * 17
  if (!p.head) return
  p.head.rotation.set(0.04 * Math.sin(t * 0.9), 0.3 + 0.1 * Math.sin(t * 0.55), 0.045 * Math.sin(t * 1.15))
  p.tail.rotation.z = 0.045 * Math.sin(t * 2.1) + 0.02 * Math.sin(t * 5.3)
  p.tail.rotation.y = 0.06 * Math.sin(t * 1.6)
}

// ---------- a server, a tree ----------
export function server(w, h, d, shell = 'shell', rows = Math.max(2, Math.round(h / 0.42))) {
  const g = new Group(), step = (h * 0.82) / rows
  g.add(box(shell, w, h, d, 0.12, 0, h / 2, 0))
  for (let i = 0; i < rows; i++) {
    const y = h * 0.11 + step * (i + 0.5)
    const s = mesh(new BoxGeometry(w * 0.78, step * 0.56, 0.05), 'slot', 0, y, d / 2 + 0.005); s.castShadow = false
    const a = ball(flat(i % 3 === 1 ? 'lampB' : 'lampA'), w * 0.27, y, d / 2 + 0.05, [0.05, 0.05, 0.03], 8); a.castShadow = false
    g.add(s, a)
  }
  return g
}
export function tree(role, size = 1, slim = 1) {
  const g = new Group()
  if (slim < 0.8) { // a fir
    g.add(pole('bark', 0.07 * size, 0.4 * size, 0, 0.2 * size, 0, 8))
    for (let i = 0; i < 3; i++) g.add(mesh(new ConeGeometry((0.5 - i * 0.11) * size, 0.66 * size, 12), role, 0, (0.62 + i * 0.36) * size, 0))
    return g
  }
  g.add(pole('bark', 0.07 * size, 0.6 * size, 0, 0.28 * size, 0, 6), ball(role, 0, 0.98 * size, 0, [0.42 * size, 0.6 * size, 0.42 * size], 14))
  return g
}

// ---------- light and the one renderer all scenes share ----------
export function stage(reach, size = 1024) {
  const s = new Scene(), sky = new HemisphereLight(), sun = new DirectionalLight()
  sun.castShadow = true
  Object.assign(sun.shadow.camera, { left: -reach, right: reach, top: reach, bottom: -reach, near: 1, far: 80 })
  sun.shadow.mapSize.set(size, size); sun.shadow.radius = 5; sun.shadow.bias = -0.0008; sun.shadow.normalBias = 0.03
  sun.position.set(-7, 15, 13)
  s.add(sky, sun, sun.target)
  s.userData.light = () => {
    sky.color.set(dark ? '#dfe9f6' : '#ffffff'); sky.groundColor.set(dark ? '#8d99ab' : '#dcdfe8'); sky.intensity = dark ? 2 : 2.45
    sun.color.set(dark ? '#ffe6c9' : '#fff2e2'); sun.intensity = dark ? 1.55 : 1.5
  }
  s.userData.sun = sun
  return s
}
export function renderer() {
  const r = new WebGLRenderer({ antialias: true, alpha: true, powerPreference: 'low-power', failIfMajorPerformanceCaveat: false })
  r.outputColorSpace = SRGBColorSpace
  r.shadowMap.enabled = true; r.shadowMap.type = PCFShadowMap
  r.setPixelRatio(1); r.setClearColor(0, 0)
  return r
}
