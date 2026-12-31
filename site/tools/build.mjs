// npm run build: makes page.js and scene.js, and opens the place for the film once film.mp4 is there.
import { build } from 'esbuild'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { gzipSync } from 'node:zlib'
import { fileURLToPath } from 'node:url'

process.chdir(fileURLToPath(new URL('..', import.meta.url)))
const three = JSON.parse(readFileSync('node_modules/three/package.json')).version
const note = (more) => `/* ${more}Made from src/ by "npm run build". */`
const shared = { bundle: true, minify: true, format: 'esm', target: ['chrome123', 'firefox120', 'safari17.5'], legalComments: 'none', logLevel: 'warning' }
await Promise.all([
  build({ ...shared, entryPoints: ['src/page.js'], outfile: 'page.js', external: ['./scene.js'], banner: { js: note('') } }),
  build({ ...shared, entryPoints: ['src/scene.js'], outfile: 'scene.js', banner: { js: note(`Contains three.js ${three}, MIT, see licences.txt. `) } }),
])

const page = readFileSync('index.html', 'utf8'), film = existsSync('film.mp4')
const next = page.replace(/<section id="film"[^>]*>/, `<section id="film"${film ? '' : ' hidden'}>`)
if (next !== page) writeFileSync('index.html', next)

const size = (f) => {
  const b = readFileSync(f), kb = (n) => (n / 1024).toFixed(1).padStart(7) + ' KB'
  return f.padEnd(28) + kb(b.length) + kb(gzipSync(b, { level: 9 }).length) + ' with gzip'
}
console.log(['index.html', 'style.css', 'first.js', 'page.js', 'font/gabarito.woff2', 'font/gabarito-tr.woff2', 'scene.js'].filter(existsSync).map(size).join('\n'))
console.log(film ? 'The film is shown.' : 'There is no film.mp4 yet, its place stays hidden.')
