// What all scenes share: colours, one soft two-tone material, and a way to put many small shapes into one mesh, so that a
// whole server or plane costs a single draw call.
import { BoxGeometry, BufferAttribute, BufferGeometry, CapsuleGeometry, CatmullRomCurve3, Color, CylinderGeometry, DataTexture, DirectionalLight, Euler, ExtrudeGeometry, HemisphereLight, LinearFilter, Matrix4, Mesh, MeshBasicMaterial, MeshToonMaterial, PerspectiveCamera, Quaternion, RedFormat, Scene, Shape, SphereGeometry, TorusGeometry, Vector3 } from 'three'
import { RoundedBoxGeometry } from 'three/examples/jsm/geometries/RoundedBoxGeometry.js'

export const TAU = Math.PI * 2
export const clamp = (x, a = 0, b = 1) => Math.min(b, Math.max(a, x))
export const lerp = (a, b, u) => a + (b - a) * u
export const smooth = x => { x = clamp(x); return x * x * (3 - 2 * x) }
export const part = (x, a, b) => clamp((x - a) / (b - a))
export const spring = x => x <= 0 ? 0 : 1 - Math.exp(-6 * x) * Math.cos(7.5 * x) // arrives a little too far, then rests
export const v = (x, y, z) => new Vector3(x, y, z)

// The colours of the panel. The squirrel and its plane keep those of the logo in both themes.
export const LOGO = { fur: '#eba25f', tail: '#d4843c', cream: '#f9e0c2', ink: '#272b31', body: '#5b8fd0', wing: '#3a6ea5', lens: '#cfe1f4', steel: '#7d8995', white: '#ffffff' }
export const colours = dark => dark ? {
  dark, ground: '#2c2a2a', far: '#364356', haze: '#2f3742', hill: '#33404f', dune: '#4d4037', cloud: '#2f3640', sun: '#f0b27a', key: '#e6eeff', keyI: 1.8, sky: '#cbd8ec', under: '#6a5f55', skyI: 1.75,
  blue: '#6f9fd6', deep: '#3f679a', pale: '#8fb0d6', apricot: '#e2954f', sand: '#c79a72', shell: '#aab4c1', slate: '#4a525e', led: '#ffd3a1', led2: '#a9d2ff', off: '#59626d', glass: '#b9d3f2', line: '#6b7684', bark: '#8a7565', tree: ['#c98a55', '#a9744a', '#5d7fa8', '#7a94b5'],
} : {
  dark, ground: '#fbecd9', far: '#c6d8ec', haze: '#eef3f8', hill: '#d5e1ee', dune: '#f4d6b3', cloud: '#fafcfe', sun: '#f8d3aa', key: '#fff3e2', keyI: 1.35, sky: '#f6f9ff', under: '#e3d2c4', skyI: 2.25,
  blue: '#7ba7dc', deep: '#4a7cb4', pale: '#c3d8f0', apricot: '#eba25f', sand: '#f7dcbc', shell: '#ffffff', slate: '#59626d', led: '#e2954f', led2: '#3a6ea5', off: '#c4ccd6', glass: '#a9c8ec', line: '#a9b4c1', bark: '#d9b591', tree: ['#efb27c', '#f3c79c', '#9dbfe6', '#b9d2ee'],
}

let ramp
export function toon(more) { // light falls in two tones with a soft edge between them, close to the flat colours of the logo
  if (!ramp) {
    const n = 64, d = new Uint8Array(n)
    for (let i = 0; i < n; i++) { const x = i / (n - 1) * 2 - 1; d[i] = 255 * (.16 * smooth((x + .75) / .7) + .62 * smooth((x + .02) / .3) + .22 * smooth((x - .55) / .4)) }
    ramp = new DataTexture(d, n, 1, RedFormat); ramp.minFilter = ramp.magFilter = LinearFilter; ramp.needsUpdate = true
  }
  return new MeshToonMaterial({ vertexColors: true, gradientMap: ramp, ...more })
}
export const plain = more => new MeshBasicMaterial({ vertexColors: true, ...more })

const M = new Matrix4(), Qn = new Quaternion(), En = new Euler(), S = v(1, 1, 1), P = v(0, 0, 0)
export class Kit { // collects shapes with their colours; a joined shape brings its own (colour null)
  constructor() { this.parts = [] }
  add(geometry, colour, at = [0, 0, 0], turn, size = 1) {
    const s = typeof size === 'number' ? [size, size, size] : size
    this.parts.push([geometry, colour && new Color(colour), new Matrix4().compose(P.set(...at), Qn.setFromEuler(En.set(...(turn || [0, 0, 0]))), S.set(...s))])
    return this
  }
  box(w, h, d, colour, at, turn, r = Math.min(w, h, d) * .18) { return this.add(rbox(w, h, d, r), colour, at, turn) }
  ball(colour, at, size, turn, fine = 0) { return this.add(ball(fine), colour, at, turn, size) }
  rod(r, h, colour, at, turn, r2 = r, n = 28) { return this.add(new CylinderGeometry(r2, r, h, n), colour, at, turn) }
  join() {
    let n = 0, m = 0
    for (const [g] of this.parts) { n += g.attributes.position.count; m += g.index ? g.index.count : g.attributes.position.count }
    const at = new Float32Array(n * 3), no = new Float32Array(n * 3), co = new Float32Array(n * 3), ix = new Uint32Array(m), p = v(0, 0, 0)
    let a = 0, b = 0
    for (const [g, c, mat] of this.parts) {
      const gp = g.attributes.position, gn = g.attributes.normal, count = gp.count, flip = mat.determinant() < 0
      const inv = M.copy(mat).invert().transpose()
      for (let i = 0; i < count; i++) {
        p.fromBufferAttribute(gp, i).applyMatrix4(mat).toArray(at, (a + i) * 3)
        const e = inv.elements, x = gn.getX(i), y = gn.getY(i), z = gn.getZ(i)
        p.set(e[0] * x + e[4] * y + e[8] * z, e[1] * x + e[5] * y + e[9] * z, e[2] * x + e[6] * y + e[10] * z).normalize().toArray(no, (a + i) * 3)
        if (c) c.toArray(co, (a + i) * 3); else p.fromBufferAttribute(g.attributes.color, i).toArray(co, (a + i) * 3)
      }
      const k = g.index ? g.index.count : count
      for (let i = 0; i < k; i++) ix[b + i] = a + (g.index ? g.index.getX(i) : i)
      if (flip) for (let i = 0; i < k; i += 3) { const q = ix[b + i]; ix[b + i] = ix[b + i + 1]; ix[b + i + 1] = q }
      a += count; b += k
    }
    const g = new BufferGeometry()
    g.setAttribute('position', new BufferAttribute(at, 3)); g.setAttribute('normal', new BufferAttribute(no, 3)); g.setAttribute('color', new BufferAttribute(co, 3)); g.setIndex(new BufferAttribute(ix, 1))
    return g
  }
  mesh(material, shadow = 3) { const m = new Mesh(this.join(), material); m.castShadow = !!(shadow & 1); m.receiveShadow = !!(shadow & 2); return m }
}

const balls = [], boxes = {}
const ball = fine => balls[fine] ||= fine ? new SphereGeometry(1, 40, 28) : new SphereGeometry(1, 20, 14)
export const rbox = (w, h, d, r, n = 2) => boxes[[w, h, d, r, n]] ||= new RoundedBoxGeometry(w, h, d, n, r)
export function rect(w, h, r) { // a rectangle with round corners
  const s = new Shape(), x = w / 2, y = h / 2
  s.moveTo(-x + r, -y); s.lineTo(x - r, -y); s.quadraticCurveTo(x, -y, x, -y + r); s.lineTo(x, y - r); s.quadraticCurveTo(x, y, x - r, y); s.lineTo(-x + r, y); s.quadraticCurveTo(-x, y, -x, y - r); s.lineTo(-x, -y + r); s.quadraticCurveTo(-x, -y, -x + r, -y)
  return s
}
export const slab = (shape, depth, bevel = depth * .3, steps = 12) => new ExtrudeGeometry(shape, { depth: depth - 2 * bevel, bevelEnabled: bevel > 0, bevelThickness: bevel, bevelSize: bevel, bevelSegments: 4, curveSegments: steps }).translate(0, 0, -(depth - 2 * bevel) / 2)
export const ring = (r, t, a = TAU, n = 40) => new TorusGeometry(r, t, 12, n, a)
export const pill = (r, l) => new CapsuleGeometry(r, l, 8, 20)

// A tube along points whose thickness changes, with round ends.
export function sweep(points, radii, { steps = 48, around = 20, closed = false, flat = 1 } = {}) {
  const c = new CatmullRomCurve3(points.map(p => p.isVector3 ? p : v(...p)), closed), f = c.computeFrenetFrames(steps, closed), at = [], ix = [], long = c.getLength()
  const radius = u => { const x = u * (radii.length - 1), i = Math.min(radii.length - 2, Math.floor(x)); return lerp(radii[i], radii[i + 1], smooth(x - i)) }
  for (let i = 0; i <= steps; i++) {
    let u = i / steps, r = radius(u)
    if (!closed) { const e = Math.min(u, 1 - u) * long / r; if (e < 1) r *= Math.sqrt(Math.max(0, 1 - (1 - e) ** 2)) + .001 }
    const p = c.getPointAt(u)
    for (let k = 0; k < around; k++) { const a = k / around * TAU, q = p.clone().addScaledVector(f.normals[i], Math.cos(a) * r).addScaledVector(f.binormals[i], Math.sin(a) * r * flat); at.push(q.x, q.y, q.z) }
  }
  for (let i = 0; i < steps; i++) for (let k = 0; k < around; k++) { const a = i * around + k, b = i * around + (k + 1) % around; ix.push(a, b, a + around, b, b + around, a + around) }
  return solid(at, ix)
}
// A body through cross-sections [x, top, bottom, half width, squareness].
export function loft(cuts, around = 36) {
  const at = [], ix = [], n = cuts.length
  for (const [x, t, b, w, q = 2.4] of cuts) for (let k = 0; k < around; k++) {
    const a = k / around * TAU, c = Math.cos(a), s = Math.sin(a)
    at.push(x, (t + b) / 2 + (t - b) / 2 * Math.sign(s) * Math.abs(s) ** (2 / q), w * Math.sign(c) * Math.abs(c) ** (2 / q))
  }
  for (let i = 0; i < n - 1; i++) for (let k = 0; k < around; k++) { const a = i * around + k, b = i * around + (k + 1) % around; ix.push(a, a + around, b, b, a + around, b + around) }
  for (const [i, turn] of [[0, 1], [n - 1, 0]]) { const m = at.length / 3, [x, t, b] = cuts[i]; at.push(x, (t + b) / 2, 0); for (let k = 0; k < around; k++) { const a = i * around + k, c = i * around + (k + 1) % around; turn ? ix.push(m, a, c) : ix.push(m, c, a) } }
  return solid(at, ix)
}
function solid(at, ix) {
  const g = new BufferGeometry(); g.setAttribute('position', new BufferAttribute(new Float32Array(at), 3)); g.setIndex(ix); g.computeVertexNormals(); return g
}

export const mobile = { v: false } // small shadow maps on small screens
// A stage: soft light from the upper left and a long lens, so that nothing is distorted. tall is what fits from top to bottom at z = 0.
export function stage(c, { at = [-6, 11, 9], reach = 8, far = 40, map = 2048 } = {}) {
  const s = new Scene(), sun = new DirectionalLight(c.key, c.keyI), sky = new HemisphereLight(c.sky, c.under, c.skyI), size = mobile.v ? map / 2 : map
  sun.position.set(...at); sun.castShadow = true; sun.shadow.mapSize.set(size, size); sun.shadow.radius = 5; sun.shadow.bias = -.0004; sun.shadow.normalBias = .035
  Object.assign(sun.shadow.camera, { left: -reach, right: reach, top: reach, bottom: -reach, near: 1, far })
  s.add(sun, sun.target, sky); s.sun = sun
  return s
}
export function lens(from, to, fov = 24) { const c = new PerspectiveCamera(fov, 1, 1, 160); c.position.set(...from); c.lookAt(...to); c.updateMatrixWorld(); return c }

export function rack(k, leds, c, { at, w = 1, h = 1.6, d = .9, colour = c.shell, rows = Math.round(h / .34), side = 0 }) { // a server
  const [x, y, z] = at
  k.add(rbox(w, h, d, .07, 1), colour, [x, y + h / 2, z], [0, side, 0])
  const n = rows, step = (h - .2) / n, put = (a, b) => [x + a * Math.cos(side) + b * Math.sin(side), z - a * Math.sin(side) + b * Math.cos(side)]
  for (let i = 0; i < n; i++) {
    const yy = y + .1 + step * (i + .5), [px, pz] = put(-w * .1, d / 2 + .004), [lx, lz] = put(w * .34, d / 2 + .012)
    k.add(new BoxGeometry(w * .56, step * .42, .03), c.slate, [px, yy, pz], [0, side, 0]); leds.add(new BoxGeometry(.085, .085, .03), (i + Math.round(x * 3)) % 3 ? c.led2 : c.led, [lx, yy, lz], [0, side, 0])
  }
}
