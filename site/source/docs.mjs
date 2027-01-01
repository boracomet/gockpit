// node docs.mjs OUT: makes the pages of the documentation out of docs/guide/{en,tr}/*.md: OUT/pages.json (for the site), and the
// words the search looks through: OUT/en.json, OUT/tr.json. It stops at a link that leads nowhere.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
const here = new URL('.', import.meta.url).pathname, guide = here + '../../docs/guide/', out = process.argv[2] + '/'
// The order of the menu.
const MENU = [
  [{ en: 'Start', tr: 'Başlangıç' }, ['install', 'first-site', 'moving']],
  [{ en: 'Every day', tr: 'Her gün' }, ['domains', 'email', 'files', 'databases', 'backups']],
  [{ en: 'For others', tr: 'Başkaları için' }, ['customers', 'selling']],
  [{ en: 'Growing', tr: 'Büyürken' }, ['servers', 'security']],
  [{ en: 'Tools', tr: 'Araçlar' }, ['command-line', 'assistants']],
  [{ en: 'Reference', tr: 'Başvuru' }, ['memory', 'help']],
]
const SAY = {
  en: { docs: 'Documentation', title: 'Gockpit documentation: guides in plain words', about: 'Short guides in plain words: install Gockpit, make a website, set up mail and backups, sell hosting, and what to do when something does not work.', lead: 'Short guides in plain words. Start with the first one, or go straight to what you need.', all: 'All pages', on: 'On this page', back: 'Before', next: 'Next', find: 'Search the guides', none: 'Nothing found.' },
  tr: { docs: 'Dokümanlar', title: 'Gockpit dokümanları: sade anlatımlı rehberler', about: 'Sade anlatımlı kısa rehberler: Gockpit kurulumu, ilk site, e-posta, yedekler, barındırma satışı ve bir şey çalışmadığında ne yapılacağı.', lead: 'Sade anlatımlı kısa rehberler. İlkinden başlayın ya da doğrudan size gerekeni açın.', all: 'Bütün sayfalar', on: 'Bu sayfada', back: 'Önceki', next: 'Sonraki', find: 'Rehberlerde ara', none: 'Bir şey bulunamadı.' },
}
const esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
const safe = s => esc(s).replace(/([\w.-])@(?=[\w-]+\.\w)/g, '$1<span>@</span>') // Cloudflare hides what looks like an e-mail address
const slug = s => s.toLowerCase().replace(/[`*]/g, '').replace(/ı/g, 'i').replace(/ş/g, 's').replace(/ğ/g, 'g').normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')
const order = MENU.flatMap(m => m[1]), group = n => MENU.find(m => m[1].includes(n))[0]
const result = [], ids = {}, links = []

for (const l of ['en', 'tr']) {
  const say = SAY[l], root = l == 'en' ? '/docs/' : '/tr/docs/', pages = {}
  for (const n of order) {
    const [, head, text] = readFileSync(`${guide}${l}/${n}.md`, 'utf8').split(/^---\n/m), f = Object.fromEntries(head.trim().split('\n').map(x => [x.slice(0, x.indexOf(': ')), x.slice(x.indexOf(': ') + 2)]))
    pages[n] = { n, ...f, text, parts: [] }
  }
  const inline = (s, n) => {
    const kept = [], keep = x => `\0${kept.push(x) - 1}\0`
    s = s.replace(/`([^`]+)`/g, (_, c) => keep(`<code>${safe(c)}</code>`))
    s = safe(s).replace(/\[([^\]]+)\]\(([^)]+)\)/g, (_, t, to) => {
      if (!/^https:/.test(to)) { const [file, part] = to.split('#'), p = file.replace(/\.md$/, ''); if (!order.includes(p)) throw new Error(`${l}/${n}: no page ${to}`); if (part) links.push([l, n, p, part]); to = root + p + '/' + (part ? '#' + part : '') }
      return keep(`<a href="${to}">`) + t + '</a>'
    }).replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>')
    while (s.includes('\0')) s = s.replace(/\0(\d+)\0/g, (_, i) => kept[i])
    return l == 'tr' ? s.replaceAll('e-posta', 'e\u2011posta').replaceAll('E-posta', 'E\u2011posta') : s
  }
  const body = p => {
    const L = p.text.trim().split('\n'), o = []; let i = 0
    while (i < L.length) {
      const x = L[i]; let m
      if (!x.trim()) { i++; continue }
      if (x.startsWith('```')) { const e = L.indexOf('```', i + 1); o.push(`<div class="code"><pre tabindex="0"><code>${safe(L.slice(i + 1, e).join('\n'))}</code></pre></div>`); i = e + 1 }
      else if (m = x.match(/^## (.+)/)) { const id = slug(m[1]); p.parts.push([id, m[1]]); (ids[l + p.n] ??= new Set()).add(id); o.push(`<h2 id="${id}">${inline(m[1], p.n)}</h2>`); i++ }
      else if (x.startsWith('> ')) { o.push(`<p class="aside">${inline(x.slice(2), p.n)}</p>`); i++ }
      else if (x.startsWith('|')) {
        const rows = []; for (; L[i]?.startsWith('|'); i++) rows.push(L[i].slice(1, -1).split('|').map(c => c.trim()))
        const num = rows[1].map(c => c.endsWith(':') ? ' class="n"' : ''), head = rows[0].map((c, k) => c ? `<th scope="col"${num[k]}>${inline(c, p.n)}</th>` : '<td></td>').join('')
        o.push(`<div class="table" tabindex="0"><table><thead><tr>${head}</tr></thead><tbody>${rows.slice(2).map(r => '<tr>' + r.map((c, k) => k ? `<td${num[k]}>${inline(c, p.n)}</td>` : `<th scope="row">${inline(c, p.n)}</th>`).join('') + '</tr>').join('')}</tbody></table></div>`)
      } else if (m = x.match(/^(- |\d+\. )/)) { const t = m[1] == '- ' ? 'ul' : 'ol', it = []; for (; /^(- |\d+\. )/.test(L[i] || ''); i++) it.push(`<li>${inline(L[i].replace(/^(- |\d+\. )/, ''), p.n)}</li>`); o.push(`<${t}>${it.join('')}</${t}>`) }
      else { o.push(`<p>${inline(x, p.n)}</p>`); i++ }
    }
    return o.join('\n')
  }
  const menu = now => MENU.map(([g, ns]) => `<div><b>${g[l]}</b><ul>${ns.map(n => `<li><a href="${root}${n}/"${n == now ? ' aria-current="page"' : ''}>${inline(pages[n].short)}</a></li>`).join('')}</ul></div>`).join('')
  const search = `<div class="find" data-words="${l}" data-none="${say.none}" hidden><label class="sr" for="q">${say.find}</label><input id="q" type="search" placeholder="${say.find}" autocomplete="off" spellcheck="false"><div class="found" role="status"></div></div>`
  const words = []
  order.forEach((n, i) => {
    const p = pages[n], html = body(p), near = [[i - 1, 'prev', say.back], [i + 1, 'next', say.next]].filter(([k]) => order[k]).map(([k, rel, t]) => `<a rel="${rel}" href="${root}${order[k]}/"><span>${t}</span>${inline(pages[order[k]].title)}</a>`).join('')
    const plain = x => x.replace(/<\/(p|li|h2|t[hdr]|pre)>/g, ' ').replace(/<[^>]+>/g, '').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&').replaceAll('\u2011', '-').replace(/\s+/g, ' ').trim()
    html.split(/(?=<h2 id=)/).forEach(part => { const m = part.match(/^<h2 id="([^"]+)">(.*?)<\/h2>([\s\S]*)/); words.push(m ? [`${root}${n}/#${m[1]}`, p.title, plain(m[2]), plain(m[3])] : [`${root}${n}/`, p.title, '', p.description + ' ' + plain(part)]) })
    result.push({ lang: l, slug: n, title: p.title, seo: `${p.title} | Gockpit`.replace(/^(.*Gockpit.*) \| Gockpit$/, "$1"), description: p.description, content: `<div class="guide"><nav class="guides" aria-label="${say.docs}">${search}<details open><summary>${say.all}</summary>${menu(n)}</details></nav>
<article><p class="crumb"><a href="${root}">${say.docs}</a> · ${group(n)[l]}</p><h1>${inline(p.title)}</h1><p class="lead">${inline(p.description)}</p>
${html}
<nav class="near" aria-label="${say.all}">${near}</nav></article>
<nav class="parts" aria-label="${say.on}"><b>${say.on}</b><ul>${p.parts.map(([id, t]) => `<li><a href="#${id}">${inline(t)}</a></li>`).join('')}</ul></nav></div>` })
  })
  result.unshift({ lang: l, slug: 'docs', title: say.docs, seo: say.title, description: say.about, content: `<div class="guide-start"><h1>${say.docs}</h1><p class="lead">${say.lead}</p>${search}${MENU.map(([g, ns]) => `<section><h2>${g[l]}</h2><ul>${ns.map(n => `<li><a href="${root}${n}/"><b>${inline(pages[n].title)}</b><span>${inline(pages[n].description)}</span></a></li>`).join('')}</ul></section>`).join('')}</div>` })
  mkdirSync(out, { recursive: true }); writeFileSync(out + l + '.json', JSON.stringify(words))
}
for (const [l, n, p, part] of links) if (!ids[l + p]?.has(part)) throw new Error(`${l}/${n}: ${p} has no part ${part}`)
writeFileSync(out + 'pages.json', JSON.stringify(result)); console.log(result.length, 'pages')
