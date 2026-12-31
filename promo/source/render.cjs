// node render.cjs stills OUT T...  |  node render.cjs film OUT PAGES [FROM TO]     needs playwright-core and Google Chrome
const fs = require('fs'), path = require('path'), { chromium } = require('playwright-core'), [, , mode, dir, ...a] = process.argv, FPS = 60
;(async () => {
  fs.mkdirSync(dir, { recursive: true })
  const b = await chromium.launch({ channel: 'chrome', args: ['--force-color-profile=srgb', '--allow-file-access-from-files'] })
  const open = async () => { const p = await b.newPage({ viewport: { width: 1920, height: 1080 } }); p.on('pageerror', e => { console.error('PAGE', e.message); process.exitCode = 1 }); p.on('requestfailed', r => { console.error('MISSING', r.url()); process.exitCode = 1 }); await p.goto('file://' + path.join(__dirname, 'film.html')); await p.evaluate(() => window.ready); return p }
  const t0 = Date.now()
  if (mode == 'stills') { const p = await open(); for (const [i, t] of a.entries()) { await p.evaluate(x => renderAt(x), +t); await p.screenshot({ path: `${dir}/${String(i).padStart(3, '0')}.jpg`, type: 'jpeg', quality: 85 }) } }
  else { const total = JSON.parse(fs.readFileSync(path.join(__dirname, 'cues.json'))).total; let f = Math.round(+(a[1] || 0) * FPS); const end = Math.round(+(a[2] || total) * FPS); await Promise.all(Array.from({ length: +a[0] || 3 }, async () => { const p = await open(); while (f < end) { const i = f++; await p.evaluate(x => renderAt(x), i / FPS); await p.screenshot({ path: `${dir}/${String(i).padStart(5, '0')}.jpg`, type: 'jpeg', quality: 95 }) } })) }
  console.log((Date.now() - t0) / 1000, 's'); await b.close()
})()
