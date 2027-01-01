// node theme.mjs OUT [FILM-URL]: makes the theme for gockpit.com (Pursae) out of the same page: OUT/theme.json, templates, assets.
// Run `node build.mjs` first. The start page is English, a page with the template "Landing (Turkish)" is the Turkish one.
import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync, existsSync, readdirSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { buildSync } from 'esbuild'
const here = new URL('.', import.meta.url).pathname, site = here + '../', out = process.argv[2] + '/', film = process.argv[3] || ''
const VERSION = readFileSync(here + 'theme/version', 'utf8').trim()
rmSync(out, { recursive: true, force: true }); mkdirSync(out + 'templates', { recursive: true }); mkdirSync(out + 'assets', { recursive: true })
const src = readFileSync(here + 'page.html', 'utf8'), one = (l, en, tr) => l == 'en' ? en : tr
const own = { // what the live site says otherwise than the files: it counts visitors
  'This page sets no cookies, counts no visitors and loads nothing from other addresses.': 'This page loads nothing from other companies. Visits are counted on this server alone.',
  'Bu sayfa çerez bırakmaz, ziyaretçi saymaz ve başka adreslerden bir şey yüklemez.': 'Bu sayfa başka şirketlerden hiçbir şey yüklemez. Ziyaretler yalnızca bu sunucuda sayılır.' }
for (const l of ['en', 'tr']) {
  let h = src.slice(src.indexOf('<body>') + 6, src.indexOf('</body>'))
  for (const [a, b] of Object.entries(own)) { if (!h.includes(a)) throw new Error('Gone: ' + a); h = h.replace(a, b) }
  h = h.replace(/<button type="button" data-lang="(tr|en)"[^>]*>(TR|EN)<\/button>/g, (_, k, name) => `<a data-lang="${k}" lang="${k}" hreflang="${k}" href="@@HOME@@${k == 'tr' ? 'tr/' : ''}" aria-label="${k == 'tr' ? 'Türkçe' : 'English'}"${k == l ? ' aria-current="page"' : ''}>${name}</a>`)
  h = h.replace(/\{\{pic (\w+) "([^"]*)" "([^"]*)"\}\}/g, (_, n, en, tr) => `<div class="${n}">` + ['light', 'dark'].map(t => `<picture class="${t}"><source media="(max-width: 640px)" srcset="img/${n}-${l}-${t}-phone.webp" width="780" height="1280"><img src="img/${n}-${l}-${t}.webp" width="1600" height="1000" loading="lazy" alt="${one(l, en, tr)}"></picture>`).join('') + '</div>')
  h = h.replace(/\{\{a "([^"]*)" "([^"]*)"\}\}/g, (_, en, tr) => one(l, en, tr)).replaceAll('e-posta', 'e\u2011posta').replace(/\{\{t "([^"]*)" "([^"]*)"\}\}/g, (_, en, tr) => one(l, en, tr))
  h = h.replaceAll('{{docs}}', `<a class="to-docs" href="@@HOME@@${l == 'tr' ? 'tr/' : ''}docs/">${one(l, 'Docs', 'Dokümanlar')}</a>`)
  h = h.replace(/(\w)@example\.com/g, '$1<span>@</span>example.com') // Cloudflare hides whole addresses, and with them the example
  const parts = h.split(/\{\{\/?film\}\}/), check = parts.join('').replaceAll('{{size}}', '')
  if (check.includes('{{')) throw new Error('Not understood: ' + check.slice(check.indexOf('{{'), check.indexOf('{{') + 80))
  h = parts.map((p, i) => i % 2 ? `{{with theme_mod . "film_url"}}${p.replaceAll('{{size}}', '').replaceAll('href="film.mp4"', 'href="{{.}}"')}{{end}}` : p).join('')
  h = h.replace(/(src|srcset)="img\//g, '$1="{{$.ThemeURI}}/img/').replaceAll('@@HOME@@', '{{$.HomeURL}}')
  // the pages of the documentation have the same top and end; what leads to a part of the start page goes there
  const home = `{{$.HomeURL}}${l == 'tr' ? 'tr/' : ''}`, cut = (a, b) => h.slice(h.indexOf(a), h.indexOf(b) + b.length)
  const top = cut('<a class="skip"', '</header>').replace(/href="#(?!main)(\w+)"/g, (_, n) => `href="${home}${n == 'start' ? '' : '#' + n}"`).replace(/(<a data-lang="(tr|en)"[^>]*href=")[^"]*"/g, (_, a, k) => `${a}{{$.HomeURL}}${k == 'tr' ? 'tr/' : ''}{{$at}}"`)
  writeFileSync(out + `templates/docs-${l}.html`, readFileSync(here + `theme/docs-${l}.html`, 'utf8').replace('@@TOP@@', () => top).replace('@@FOOT@@', () => cut('<footer>', '</footer>')))
  writeFileSync(out + `templates/${l == 'en' ? 'front-page' : 'landing-tr'}.html`, `<!doctype html>
<html lang="${l}" data-theme="" data-front="${l}">
<head>
{{template "head" .}}<link rel="alternate" hreflang="en" href="{{.HomeURL}}">
<link rel="alternate" hreflang="tr" href="{{.HomeURL}}tr/">
<link rel="alternate" hreflang="x-default" href="{{.HomeURL}}">
<script src="{{.ThemeURI}}/first.js?ver={{.Theme.Version}}"></script>
{{.Head}}
<script type="module" src="{{.ThemeURI}}/page.js?ver={{.Theme.Version}}"></script>
</head>
<body class="{{.BodyClass}}">
{{.BodyOpen}}${h}{{.Footer}}{{.AdminBar}}
</body>
</html>
`)
}
for (const f of ['shell', 'index', 'page', 'single', '404']) cpSync(here + `theme/${f}.html`, out + `templates/${f}.html`)
for (const f of ['img', 'fonts']) cpSync(site + f, out + 'assets/' + f, { recursive: true })
for (const f of ['page.js', 'scenes.js', 'three.LICENSE.txt']) cpSync(site + f, out + 'assets/' + f)
const small = { minify: true, target: ['es2022', 'safari17.5'], legalComments: 'none' }
for (const f of ['first.js', 'pages.js', 'docs.js']) buildSync({ ...small, entryPoints: [here + 'theme/' + f], format: f == 'first.js' ? 'iife' : 'esm', outfile: out + 'assets/' + f })
writeFileSync(out + 'assets/style.css', readFileSync(site + 'style.css', 'utf8') + readFileSync(here + 'theme/pages.css', 'utf8'))
if (existsSync(here + 'theme/screenshot.png')) cpSync(here + 'theme/screenshot.png', out + 'assets/screenshot.png')
const words = out + '../docs/'; execFileSync(process.execPath, [here + 'docs.mjs', words], { stdio: 'inherit' }) // the texts themselves are pages of the site, see README
for (const l of ['en', 'tr']) cpSync(words + l + '.json', out + `assets/guide-${l}.json`)
writeFileSync(out + 'theme.json', JSON.stringify({ slug: 'gockpit', name: 'Gockpit', version: VERSION, description: 'The landing page of Gockpit in English and Turkish, with its four scenes.', author: 'boracomet',
  ...(existsSync(here + 'theme/screenshot.png') && { screenshot: 'assets/screenshot.png' }), menu_locations: [{ id: 'primary', name: 'Menu on plain pages' }], page_templates: { 'landing-tr': 'Landing (Turkish)', 'docs-en': 'Guide (English)', 'docs-tr': 'Guide (Turkish)' },
  styles: [{ handle: 'gockpit-style', src: 'assets/style.css' }], preload_fonts: ['assets/fonts/gabarito.woff2'], block_styles: true,
  palette: [['Ink', 'ink', '#272b31'], ['Blue', 'blue', '#3a6ea5'], ['Apricot', 'apricot', '#e2954f'], ['Sand', 'sand', '#fcefe0']].map(([name, slug, color]) => ({ name, slug, color })),
  supports: { 'title-tag': true, 'post-thumbnails': true, 'responsive-embeds': true, html5: ['search-form', 'comment-form', 'gallery', 'caption'] },
  customizer: { sections: [{ id: 'gockpit_film', title: 'Film', priority: 40, settings: [{ id: 'film_url', label: 'Address of the film (MP4). Empty: no film on the page', type: 'text', default: film }] }] } }, null, 2) + '\n')
console.log('theme', VERSION, readdirSync(out + 'templates').join(' '))
