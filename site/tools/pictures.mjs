// npm run pictures: photographs the panel for the page. First start the samples: go run ./cmd/preview (http://localhost:8099).
//   node tools/pictures.mjs [ADDRESS]
import { open, webp } from './browser.mjs'

const at = process.argv[2] || 'http://localhost:8099', PASSWORD = 'Ornek-Parola-2026' // the one of internal/stand/stand.go
const LOOKS = { own: ['bora@panel.example', 'Bora', ''], cpanel: ['defne@kahve.example', 'Defne Kahve', 'cpanel'], plesk: ['defne@kahve.example', 'Defne Kahve', 'plesk'] }
const chrome = await open(), dark = await chrome.newPage()
let sum = 0
for (const [look, [email, name, skin]] of Object.entries(LOOKS)) {
  const ctx = await chrome.newContext({ viewport: { width: 1280, height: 800 }, deviceScaleFactor: 2, reducedMotion: 'reduce' }), p = await ctx.newPage()
  await p.goto(at + '/login')
  await p.fill('[name=email]', email); await p.fill('[name=password]', PASSWORD)
  await Promise.all([p.waitForURL((u) => !u.pathname.startsWith('/login')), p.click('button.main')])
  for (const locale of ['en', 'tr']) {
    await p.goto(at + '/account')
    await p.check(`[name=skin][value="${skin}"]`, { force: true }); await p.selectOption('#f-locale', locale); await p.fill('#f-name', name)
    await Promise.all([p.waitForResponse((r) => r.url().includes('/account/look')), p.click('form:has([name=skin]) button.main')])
    for (const theme of ['light', 'dark']) {
      await p.emulateMedia({ colorScheme: theme })
      const take = async (file, w, h, sizes) => {
        await p.setViewportSize({ width: w, height: h }); await p.goto(at + '/'); await p.waitForTimeout(500)
        const png = await p.screenshot()
        for (const [end, width] of sizes) sum += await webp(dark, png, `${file}-${locale}-${theme}${end}.webp`, width)
      }
      await take(look, 1280, 800, [['', 1600], ['-s', 800]])
      if (look === 'own') await take('hand', 390, 756, [['', 480]])
    }
  }
  await ctx.close()
}
console.log((sum / 1024).toFixed(0) + ' KB of pictures')
await chrome.close()
