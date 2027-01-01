// Takes the pictures of the panel in docs/img, which README.md shows. Needs Google Chrome and a fresh panel with sample data:
//   go run ./cmd/preview -port 8123 &   then   node readme.mjs
import { chromium } from 'playwright-core'
import { mkdirSync, readFileSync } from 'node:fs'

const here = new URL('.', import.meta.url).pathname, out = here + '../../docs/img/', at = process.env.PANEL || 'http://localhost:8123'
const password = readFileSync(here + '../../internal/stand/stand.go', 'utf8').match(/Password\s*=\s*"([^"]+)"/)[1]
mkdirSync(out, { recursive: true })
const b = await chromium.launch({ channel: 'chrome' })
const enter = async (email, dark, lang = 'en') => {
  const c = await b.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: dark ? 'dark' : 'light', locale: lang }), p = await c.newPage()
  await p.goto(at + '/login'); await p.fill('[name=email]', email); await p.fill('[name=password]', password); await p.press('[name=password]', 'Enter'); await p.waitForURL(u => !u.pathname.startsWith('/login'))
  return p
}
const shot = async (p, name, path, then) => {
  await p.goto(at + path); await then?.(p); await p.waitForTimeout(700)
  await p.screenshot({ path: `${out}${name}.jpg`, type: 'jpeg', quality: 82 }); console.log(name, p.url().slice(at.length), await p.title())
}
const look = (p, name, lang, skin = '') => p.evaluate(x => fetch('/account/look', { method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify(x) }).then(r => { if (!r.ok) throw new Error(r.status) }), { name, locale: lang, skin, news: true })
for (const lang of ['en', 'tr']) {
  const p = await enter('bora@panel.example', false, lang), q = await enter('bora@panel.example', true, lang), c = await enter('defne@kahve.example', false, lang)
  await look(p, 'Bora', lang)
  for (const [n, path] of [['home', '/'], ['apps', '/apps'], ['site', '/sites/1'], ['databases', '/databases'], ['server', '/servers/1'], ['customers', '/customers'], ['orders', '/orders'], ['ai', '/ai']]) await shot(p, `${n}-${lang}`, path)
  await shot(c, `files-${lang}`, '/files?path=sites/kahve.example/public', async f => { const two = f.getByRole('button', { name: /^(Two windows|İki pencere)$/ }); if (await two.count()) await two.click() })
  await shot(q, `home-${lang}-dark`, '/')
  for (const skin of ['cpanel', 'plesk']) { await look(c, 'Defne Kahve', lang, skin); await shot(c, `${skin}-${lang}`, '/') }
  await look(c, 'Defne Kahve', lang)
}
await b.close()
