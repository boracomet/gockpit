// Takes the still pictures of all scenes, shown before three.js has loaded and wherever it does not run. Needs Google Chrome.
import { chromium } from 'playwright-core'
import { build } from 'esbuild'
import { mkdirSync, writeFileSync } from 'node:fs'

const here = new URL('.', import.meta.url).pathname, out = here + '../img/'
mkdirSync(out, { recursive: true })
const code = (await build({ stdin: { contents: `import { aim, make, painter } from './scenes.js'
  window.shot = async (name, dark, w, h, small, q, back) => {
    const r = painter(); r.setSize(w * 2, h * 2, false); const s = make[name](dark); aim(s, w, h, small); s.update(0, q, { x: 0, y: 0 }); r.render(s.scene, s.camera)
    const c = document.createElement('canvas'); c.width = w; c.height = h; const g = c.getContext('2d'); g.imageSmoothingQuality = 'high'
    if (back) { const f = g.createLinearGradient(0, 0, 0, h); f.addColorStop(0, back[0]); f.addColorStop(.72, back[1]); g.fillStyle = f; g.fillRect(0, 0, w, h) }
    g.drawImage(r.domElement, 0, 0, w, h); const b = await new Promise(f => c.toBlob(f, 'image/webp', .8)); r.dispose(); r.forceContextLoss()
    return new Promise(f => { const d = new FileReader(); d.onload = () => f(d.result.split(',')[1]); d.readAsDataURL(b) })
  }`, resolveDir: here }, bundle: true, write: false, format: 'iife', logLevel: 'warning' })).outputFiles[0].text
const b = await chromium.launch({ channel: 'chrome' }), p = await b.newPage()
await p.addScriptTag({ content: code })
const list = [['flight', 2400, 860, false, 0], ['flight-small', 1120, 700, true, 0], ['shelf', 1050, 990, false, .5], ['weight', 1888, 800, false, 1], ['weight-small', 910, 806, true, 1], ['share', 1050, 930, false, 1]]
for (const [name, w, h, small, q] of list) for (const dark of [false, true]) {
  const d = Buffer.from(await p.evaluate(a => shot(...a), [name.split('-')[0], dark, w, h, small, q]), 'base64'); writeFileSync(`${out}${name}-${dark ? 'dark' : 'light'}.webp`, d); console.log(name, dark ? 'dark' : 'light', d.length)
}
const f = Buffer.from(await p.evaluate(a => shot(...a), ['flight', false, 1600, 900, false, 0, ['#d6e5f5', '#eef3f8']]), 'base64'); writeFileSync(out + 'film.webp', f); console.log('film', f.length)
await b.close()
