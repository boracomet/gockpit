// Makes the page in the folder above from the files here. The page itself needs nothing but a server for static files.
import { build } from 'esbuild'
import { existsSync, readFileSync, statSync, writeFileSync, copyFileSync } from 'node:fs'
import { gzipSync, brotliCompressSync } from 'node:zlib'

const here = new URL('.', import.meta.url).pathname, out = here + '../', film = existsSync(out + 'film.mp4')
let h = readFileSync(here + 'page.html', 'utf8')
h = h.replace(/\s*(<li>)?\{\{docs\}\}(<\/li>)?/g, '') // only the live site has the guides
h = h.replace(/\{\{film\}\}([\s\S]*?)\{\{\/film\}\}/g, film ? '$1' : '') // the film shows up once film.mp4 is there
if (film) h = h.replaceAll('{{size}}', `(${Math.round(statSync(out + 'film.mp4').size / 1e6)} MB)`)
h = h.replace(/\{\{pic (\w+) "([^"]*)" "([^"]*)"\}\}/g, (_, n, en, tr) => `<div class="${n}">` + [['en', en], ['tr', tr]].flatMap(([l, alt]) => ['light', 'dark'].map(t => `<picture lang="${l}" class="${t}"><source media="(max-width: 640px)" srcset="img/${n}-${l}-${t}-phone.webp" width="780" height="1280"><img src="img/${n}-${l}-${t}.webp" width="1600" height="1000" loading="lazy" alt="${alt}"></picture>`)).join('') + '</div>')
h = h.replace(/([a-z-]+)="\{\{a "([^"]*)" "([^"]*)"\}\}"/g, '$1="$2" data-on="$1" data-en="$2" data-tr="$3"')
h = h.replaceAll('e-posta', 'e\u2011posta') // never broken at its hyphen
h = h.replace(/\{\{t "([^"]*)" "([^"]*)"\}\}/g, '<span lang="en">$1</span><span lang="tr">$2</span>')
if (h.includes('{{')) throw new Error('Not understood: ' + h.slice(h.indexOf('{{'), h.indexOf('{{') + 80))
writeFileSync(out + 'index.html', h)

// Parts of three.js this page never reaches are left out: it uses the toon, basic and shadow materials only, no reflections and no
// headset. The remaining shader text loses its comments and indents. A part that is needed after all shows up as a shader error.
const unused = { name: 'unused', setup(b) {
  b.onResolve({ filter: /^three$/ }, () => ({ path: here + 'node_modules/three/src/Three.js' }))
  b.onLoad({ filter: /WebXRManager\.js$/ }, () => ({ contents: 'export class WebXRManager { constructor() { this.enabled = this.isPresenting = false } setAnimationLoop() {} addEventListener() {} removeEventListener() {} dispose() {} getCamera() {} hasDepthSensing() { return false } getEnvironmentBlendMode() {} updateCamera() {} }' }))
  b.onLoad({ filter: /(PMREMGenerator|BackgroundBlurGenerator)\.js$/ }, a => ({ contents: `export class ${a.path.match(/(\w+)\.js$/)[1]} { dispose() {} }` }))
  b.onLoad({ filter: /ShaderLib\/(meshphysical|meshphong|meshlambert|meshmatcap|meshnormal|points|sprite|linedashed|equirect|backgroundCube|cube)\.glsl\.js$/ }, () => ({ contents: "export const vertex = '', fragment = ''" }))
  b.onLoad({ filter: /ShaderChunk\/\w+\.glsl\.js$/ }, a => /\/(lights_physical|lights_phong|lights_lambert|transmission|iridescence|clearcoat|envmap_physical|roughnessmap|metalnessmap)\w*\.glsl/.test(a.path) ? { contents: "export default ''" } : lean(a))
  b.onLoad({ filter: /ShaderLib\/\w+\.glsl\.js$/ }, lean)
} }
const lean = a => ({ contents: readFileSync(a.path, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').replace(/(^|[^:])\/\/.*$/gm, '$1').replace(/^[ \t]+/gm, '').replace(/\n{2,}/g, '\n') })
const o = { minify: true, target: ['es2022', 'safari17.5'], legalComments: 'none', logLevel: 'warning' }
const m = await build({ ...o, entryPoints: [here + 'scenes.js'], bundle: true, plugins: [unused], metafile: true, format: 'esm', outfile: out + 'scenes.js', banner: { js: '/* Contains three.js, MIT, see three.LICENSE.txt */' } })
await build({ ...o, entryPoints: [here + 'page.js'], format: 'esm', outfile: out + 'page.js' })
await build({ ...o, entryPoints: [here + 'first.js'], outfile: out + 'first.js' })
await build({ ...o, entryPoints: [here + 'style.css'], bundle: true, outfile: out + 'style.css', external: ['fonts/*', 'img/*'] })
copyFileSync(here + '../../internal/web/static/logo.svg', out + 'img/logo.svg')
copyFileSync(here + 'node_modules/three/LICENSE', out + 'three.LICENSE.txt')
for (const f of ['index.html', 'style.css', 'first.js', 'page.js', 'scenes.js']) { const b = readFileSync(out + f); console.log(f.padEnd(12), String(b.length).padStart(7), 'gzip', String(gzipSync(b, { level: 9 }).length).padStart(6), 'brotli', String(brotliCompressSync(b).length).padStart(6)) }

if (process.argv[2] == 'why') console.log(Object.entries(Object.values(m.metafile.outputs)[0].inputs).map(([f, x]) => [x.bytesInOutput, f.replace('node_modules/three/src/', '')]).sort((a, b) => b[0] - a[0]).slice(0, 60).map(x => x.join(' ')).join('\n'))
