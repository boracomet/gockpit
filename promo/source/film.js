// The film of Gockpit. Every picture is computed from its time, so it comes out the same each time: renderAt(seconds).
const Q = window.Q, W = Q.w, ids = ['meet', 'parts', 'run', 'apps', 'feel', 'memory', 'people', 'sell', 'ways', 'end']
const cl = (x, a = 0, b = 1) => Math.min(b, Math.max(a, x)), lerp = (a, b, u) => a + (b - a) * u
const io = u => { u = cl(u); return u * u * u * (u * (u * 6 - 15) + 10) }, out = u => 1 - Math.pow(1 - cl(u), 4), P = (t, a, d) => cl((t - a) / d)
const spring = u => { u = cl(u); return 1 - Math.exp(-6.2 * u) * Math.cos(u * 7.6) }
const seed = n => { const x = Math.sin(n * 127.1 + 11.7) * 43758.5; return x - Math.floor(x) }
const hex = h => [1, 3, 5].map(i => parseInt(h.slice(i, i + 2), 16)), mix = (a, b, u) => { a = hex(a); b = hex(b); return '#' + a.map((v, i) => Math.round(lerp(v, b[i], u)).toString(16).padStart(2, '0')).join('') }
const at = (list, t) => { let i = 0; while (i < list.length - 1 && list[i + 1][0] <= t) i++; if (i == list.length - 1) return [list[i], list[i], 0]; return [list[i], list[i + 1], io((t - list[i][0]) / (list[i + 1][0] - list[i][0]))] }

// ---- where the camera is: it flies from stop to stop, a little before a sentence starts
const MV = 1.9, go = ids.map((k, i) => i ? Q[k].at - 1.35 : -9)
const cam = t => { let c = 0; for (let i = 1; i < ids.length; i++) c += io(P(t, go[i], MV)); return c }

// ---- the sky: [time, top, bottom, clouds, sea, night]
const dusk = W.dark - .1, day = Q.memory.end + .5
const SKY = [
  [0, '#d5e4f5', '#fdf0e0', '#ffffff', '#c3d7ee', 0], [Q.parts.at, '#cfe1f4', '#f6f3ee', '#ffffff', '#bcd3ec', 0], [Q.apps.end, '#c6dbf1', '#eef3f8', '#ffffff', '#b4cde9', 0],
  [dusk, '#c6dbf1', '#f7ead9', '#ffffff', '#b4cde9', 0], [dusk + 1.5, '#1a1d21', '#33404f', '#3a4653', '#2b3846', 1], [day, '#1a1d21', '#33404f', '#3a4653', '#2b3846', 1],
  [day + 2, '#a9c5e6', '#f9d3a8', '#fff4e6', '#9fbfe3', 0], [Q.end.at, '#c3d9f0', '#fbe0c0', '#ffffff', '#aecae9', 0]]
const sky = t => { const [a, b, u] = at(SKY, t); return { top: mix(a[1], b[1], u), low: mix(a[2], b[2], u), cloud: mix(a[3], b[3], u), sea: mix(a[4], b[4], u), n: lerp(a[5], b[5], u) } }

const $ = (h, p) => { const d = document.createElement('div'); d.innerHTML = h.trim(); const e = d.firstChild; p.append(e); return e }
const st = ids.map(() => $('<div class="st"></div>', document.querySelector('#stations')))
const L = [], el = (i, html, x, y, f) => { const e = $(html, st[i]); e.classList.add('a'); e.style.left = x + 'px'; e.style.top = y + 'px'; L.push([e, f, i]); return e }
const show = (a, dy = 34, d = .95) => t => { const u = out(P(t, a, d)); return { o: u, y: (1 - u) * dy } }
const swap = (a, b) => t => { const u = out(P(t, a, .9)), v = io(P(t, b, .6)); return { o: u * (1 - v), y: (1 - u) * 34 - v * 30 } }
const ICON = { globe: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18ZM3 12h18M12 3c3 2.5 4 5.5 4 9s-1 6.5-4 9c-3-2.5-4-5.5-4-9s1-6.5 4-9Z', db: 'M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3ZM4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3', mail: 'M3 6h18v12H3ZM3 7l9 6.5L21 7', sign: 'M12 3v18M5 5h12l3 3-3 3H5ZM9 21h6', lock: 'M5 11h14v9H5ZM8 11V8a4 4 0 0 1 8 0v3M12 14.5v2', box: 'M4 4h16v5H4ZM5.5 9v11h13V9M10 13h4', server: 'M4 4h16v7H4ZM4 13h16v7H4ZM7.5 7.5h.01M7.5 16.5h.01M11 7.5h6M11 16.5h6' }
const icon = (n, c) => `<svg viewBox="0 0 24 24" stroke="${c}"><path d="${ICON[n]}"/></svg>`
const B = '#3a6ea5', O = '#c9762f', X = 120

// ---- 0 meet: the letters appear in the wake of the plane
'Gockpit'.split('').forEach((c, k) => { const x = [0, 137, 253, 352, 456, 568, 625][k]; el(0, `<h1 style="font-size:210px;font-weight:800">${c}</h1>`, X + x, 330, t => { const u = spring(P(t, .62 + k * .1, 1.1)); return { o: P(t, .62 + k * .1, .2), y: (1 - u) * 60, r: (1 - u) * -8 } }) })
el(0, '<h2 style="font-size:58px">A hosting panel for your own server.</h2>', X + 8, 572, show(W.panel - .15))
el(0, '<h2 style="font-size:58px;font-weight:700"><span style="color:#97501a">Written in Go.</span></h2>', X + 8, 654, show(W.go - .15))

// ---- 1 parts: six tiles become one panel
el(1, '<h1>Everything a server needs</h1>', X, 110, swap(Q.parts.at - .3, W.one - .6))
el(1, '<h1>One program looks after it</h1>', X, 110, show(W.one + .02))
const TI = [['Websites', 'globe', B], ['Databases', 'db', O], ['E-mail', 'mail', B], ['DNS', 'sign', O], ['Certificates', 'lock', B], ['Backups', 'box', O]]
el(1, '<div class="win" style="width:1010px;height:631px"><img src="img/light-home.jpg"></div>', X, 268, t => { const u = spring(P(t, W.one + .35, 1.3)); return { o: P(t, W.one + .3, .3), s: lerp(.72, 1, u) } })
TI.forEach(([n, i, c], k) => { const x = X + k % 3 * 340, y = 330 + Math.floor(k / 3) * 190, a = W.tiles[k] - .12
  el(1, `<div class="tile">${icon(i, c)}${n}</div>`, x, y, t => { const u = spring(P(t, a, 1)), g = io(P(t, W.one - .2 + k * .04, .85)); return { o: P(t, a, .18) * (1 - P(t, W.one + .45 + k * .03, .25)), x: g * (X + 505 - 155 - x), y: (1 - u) * 60 + g * (583 - 79 - y), s: lerp(lerp(.8, 1, u), .62, g) } }) })

// ---- 2 run: thirteen PHP versions slide by, then the others, then the web servers
el(2, '<h1>Runs what you run</h1>', X, 110, show(Q.run.at - .3))
const V = ['5.6', '7.0', '7.1', '7.2', '7.3', '7.4', '8.0', '8.1', '8.2', '8.3', '8.4', '8.5', '8.6'], pos = t => io(P(t, W.from + .15, W.to - W.from + .35)) * (V.length - 1)
el(2, '<div class="chip" style="background:#3a6ea5;width:172px;justify-content:center;padding:0;height:104px">PHP</div>', X, 268, show(Q.run.at + .1))
const strip = el(2, '<div style="width:880px;height:150px;overflow:hidden;-webkit-mask:linear-gradient(90deg,#0000,#000 70px 800px,#0000)"></div>', X + 188, 245, show(Q.run.at + .25))
const vs = V.map(v => $(`<div class="v a" style="top:31px">${v}</div>`, strip))
el(2, '<div class="chip" style="background:#2f8159">Node.js</div>', X, 412, t => { const u = spring(P(t, W.node, 1.1)); return { o: P(t, W.node, .2), y: (1 - u) * 50 } })
el(2, '<div class="chip" style="background:#c9762f">Python</div>', X + 250, 412, t => { const u = spring(P(t, W.python, 1.1)); return { o: P(t, W.python, .2), y: (1 - u) * 50 } })
el(2, '<div class="chip" style="background:#fff;color:#59626d;font-weight:600">plain pages, Go, Ruby, Java</div>', X + 484, 412, t => { const u = spring(P(t, W.python + .5, 1.1)); return { o: P(t, W.python + .5, .2), y: (1 - u) * 50 } })
;[['shop.example', 'nginx', B], ['api.example', 'Apache', O], ['blog.example', 'OpenLiteSpeed', '#2f8159']].forEach(([d, s, c], k) => { const y = 582 + k * 112, a = W.web[k] - .1
  el(2, `<div class="row" style="width:360px">${d}</div>`, X, y, show(a - .15, 26, .8))
  el(2, `<div style="width:236px;height:6px;border-radius:3px;background:${c}"></div>`, X + 372, y + 43, t => ({ sx: out(P(t, a + .05, .7)), left: 1, x: 0 }))
  el(2, `<div class="chip" style="background:${c};height:92px">${s}</div>`, X + 620, y, t => { const u = spring(P(t, a + .3, 1)); return { o: P(t, a + .3, .18), s: lerp(.8, 1, u) } }) })
el(2, '<h2>Each site picks its own.</h2>', X + 4, 934, show(W.site - .1))

// ---- 3 apps: a press, and the program is there
el(3, '<h1>One click, one program</h1>', X, 96, show(Q.apps.at - .3))
el(3, '<div class="win" style="width:980px;height:612px"><img src="img/light-apps.jpg"></div>', X, 236, t => { const u = spring(P(t, W.press1 - .3, 1.2)); return { o: P(t, W.press1 - .3, .2), y: (1 - u) * 90 } })
;[['WordPress', 'blog.example', B], ['PrestaShop', 'shop.example', O], ['phpBB', 'forum.example', B], ['Nextcloud', 'cloud.example', O]].forEach(([n, d, c], k) => el(3, `<div class="card" style="width:400px;height:112px;padding:20px 24px;border-left:10px solid ${c}"><svg viewBox="0 0 24 24" width="44" height="44" style="float:right;margin-top:12px"><circle cx="12" cy="12" r="11" fill="#2f8159"/><path d="M6.800 12.400 10.400 16 17.300 8.800" fill="none" stroke="#fff" stroke-width="2.500" stroke-linecap="round" stroke-linejoin="round"/></svg>${n}<small>${d}</small></div>`, X + 860 + k % 2 * 40, 210 + k * 132, t => { const u = spring(P(t, W.app[k] - .1, 1)); return { o: P(t, W.app[k] - .1, .18), x: (1 - u) * 70, s: lerp(.8, 1, u) } }))
;[['69 free programs', W.sixty, B], ['every download checked', W.check, '#2f8159'], ['a backup before every update', W.keep, O]].reduce((x, [n, a, c], k) => { const w = [330, 430, 540][k]
  el(3, `<div class="chip" style="background:${c};width:${w}px;height:80px;padding:0;justify-content:center;font-size:34px">${n}</div>`, x, 890, t => { const u = spring(P(t, a - .1, 1)); return { o: P(t, a - .1, .18), y: (1 - u) * 44 } }); return x + w + 18 }, X)

// ---- 4 feel: the two layouts people know, then the lights go out
el(4, '<h1>Feels like home</h1>', X, 96, show(Q.feel.at - .3))
const look = (img, x, y, a, tag, ty) => { const e = el(4, `<div class="win" style="width:760px;height:475px"><img src="img/${img}-home.jpg"><div class="dark"><img src="img/${img}d-home.jpg"></div></div>`, x, y, t => { const u = spring(P(t, a, 1.2)); return { o: P(t, a, .25), y: (1 - u) * 110, r: (1 - u) * 4 } })
  el(4, `<div class="tag">${tag}</div>`, x + 26, y + ty, t => { const u = spring(P(t, a + .4, 1)); return { o: P(t, a + .4, .2), s: lerp(.7, 1, u) } }); return e.querySelector('.dark') }
const darks = [look('cp', X, 262, W.cp - .3, 'arranged like cPanel', -32), look('pl', X + 330, 540, W.pl - .15, 'arranged like Plesk', -32)]

// ---- 5 memory: clouds that carry what a whole server takes while it rests
const REST = { cloud: 960, virtual: 705, all: 256, own: 45 } // MB, fresh server without websites; where from: site/README.md
el(5, '<h1>Now, memory</h1>', X, 96, show(Q.memory.at - .3))
el(5, '<h2>A fresh server at rest, no websites yet</h2>', X + 4, 204, show(Q.memory.at + .5))
const MB = .29, C2 = 'M0 60A44 44 0 0 1 44 14 62 62 0 0 1 160-6 48 48 0 0 1 244 20 38 38 0 0 1 246 96H44A40 40 0 0 1 0 60Z'
const load = (x, a, name, low, high, how, asks) => { // a cloud, two ropes and what hangs on them; a striped part is the spread of reported numbers
  const w = 236, h = (high || low) * MB, a1 = a + .55, drop = t => 30 * (high || low) / 1500 * spring(P(t, a1, 1.5)), sway = t => 4 * Math.sin(t * 1.3 + x)
  el(5, `<svg width="300" height="130" viewBox="-6 -24 300 130" style="overflow:visible"><path d="${C2}" fill="#77818e"/><path d="M48 92V150M236 92V150" stroke="#77818e" stroke-width="5"/></svg>`, x - 30, 346, t => { const u = spring(P(t, a - .5, 1.2)); return { o: P(t, a - .5, .25), y: (1 - u) * -60 + drop(t) + sway(t) } })
  el(5, `<div class="block" style="width:${w}px;height:${h}px;flex-direction:column;font-size:44px;line-height:1.1;text-align:center;background:${high ? `linear-gradient(#b0b8c2 ${low / high * 100}%,#0000 0),repeating-linear-gradient(135deg,#b0b8c2 0 5px,#5b6570 5px 14px)` : '#b0b8c2'}"><div${high ? ` style="height:${low / high * 100}%;display:flex;align-items:center;font-size:38px;align-self:center"` : ''}>${high ? `${low}–<br>${high.toLocaleString('en')} MB` : `${low} MB`}</div>${high ? '<div style="flex:1"></div>' : ''}</div>`, x, 492, t => { const u = spring(P(t, a1, 1.1)); return { o: P(t, a1, .15), y: (1 - u) * -90 + drop(t) + sway(t) } })
  el(5, `<div style="width:300px;text-align:center;font-size:36px;font-weight:700;line-height:1.1">${name}<div style="font-size:22px;font-weight:600;color:${high ? '#f3bd8c' : '#abb3be'}">${how}</div><div style="font-size:19px;font-weight:600;color:#abb3be">${asks}</div></div>`, x - 32, 268, show(a - .4)) }
load(X + 20, W.acp, 'cPanel', 800, 1500, 'reported', 'asks for at least 2 GB')
load(X + 320, W.apl, 'Plesk', 600, 1200, 'reported', 'at least 1 GB + 1 GB swap')
load(X + 620, W.mcp, 'CloudPanel', REST.cloud, 0, 'measured', 'asks for at least 2 GB')
load(X + 920, W.mpl, 'Virtualmin', REST.virtual, 0, 'measured', 'asks for at least 1 GB')
el(5, '<div class="small" style="width:1240px;font-size:20px">Measured: the whole server, Linux included, Debian 13, 4 GB, ten idle minutes; CloudPanel and Virtualmin with a database: dreamhost.com, October 2026; Gockpit, which adds a database when needed: ourselves, 31 December 2026. Reported: panel and services, ranges collected by panelica.com, March 2026, method unknown. Minimums: the makers, January 2027.</div>', X, 975, show(W.acp + 1))
el(5, `<div style="font-size:44px;font-weight:800;color:#9cc0ec;white-space:nowrap">The panel itself: ${REST.own} MB</div>`, 1330, 176, show(W.own - .1))

// ---- 6 people: from you to resellers to their customers, and to more servers
el(6, '<h1>Your customers fly along</h1>', X, 96, show(Q.people.at - .3))
const wire = el(6, '<svg width="1200" height="800" viewBox="0 0 1200 800" fill="none" stroke="#3a6ea5" stroke-width="5" stroke-linecap="round"></svg>', X, 230, () => ({}))
const lines = [], join = (d, a) => { const p = document.createElementNS('http://www.w3.org/2000/svg', 'path'); p.setAttribute('d', d); p.setAttribute('pathLength', 1); p.setAttribute('stroke-dasharray', '1 1'); wire.append(p); lines.push([p, a]) }
const person = (x, y, w, a, name, sub, bars, c) => el(6, `<div class="card" style="width:${w}px;${c || ''}">${name}<small>${sub}</small>${bars.map(b => `<div class="bar"><i data-v="${b}" style="width:${b}%"></i></div>`).join('')}</div>`, X + x, 230 + y, t => { const u = spring(P(t, a, 1.1)); return { o: P(t, a, .2), y: (1 - u) * 46, grow: out(P(t, W.lim + .1, 1.1)) } })
join('M330 66H430', W.acc - .1); join('M330 66C390 66 370 246 430 246', W.acc); join('M165 130V432', W.res); join('M330 490H430', W.res + .45); join('M330 490C390 490 370 610 430 610', W.res + .6)
person(0, 10, 330, Q.people.at + .1, 'You', 'the administrator', [], 'background:#e3edf8')
person(430, 0, 330, W.acc - .05, 'Defne', 'customer', [60, 34]); person(430, 180, 330, W.acc + .15, 'Kaan', 'customer', [30, 72])
person(0, 432, 330, W.res, 'Ege', 'reseller, with a share of his own'.replace('his', 'their'), [], 'background:#fcefe0')
person(430, 424, 330, W.res + .5, 'Ada', 'customer of Ege', [45, 20]); person(430, 604, 330, W.res + .65, 'Mert', 'customer of Ege', [80, 55])
;[0, 1, 2].forEach(k => el(6, `<div class="card" style="width:270px;height:150px;padding:20px 24px"><svg viewBox="0 0 24 24" width="52" height="52" fill="none" stroke="${[B, O, '#2f8159'][k]}" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="${ICON.server}"/></svg><div style="font-size:29px;margin-top:6px">${['panel', 'web-2', 'web-3'][k]}<span style="float:right;width:14px;height:14px;border-radius:7px;background:#2f8159;margin-top:10px"></span></div></div>`, X + 830, 240 + k * 180, t => { const a = k ? W.srv + .1 + k * .28 : Q.people.at + .3, u = spring(P(t, a, 1.1)); return { o: P(t, a, .2), x: (1 - u) * 60 } }))

// ---- 7 sell: a shop takes the order, the panel does the rest. The code is the one of integrations/node.
el(7, '<h1>Ready for your shop</h1>', X, 90, show(Q.sell.at - .3))
;[['WHMCS', W.bill[0]], ['HostBill', W.bill[1]], ['Blesta', W.bill[1] + .28], ['WISECP', W.bill[1] + .4], ['FOSSBilling', W.bill[1] + .52], ['Clientexec', W.bill[1] + .64]].reduce((x, [n, a], k) => { const w = [204, 218, 168, 186, 236, 220][k]
  el(7, `<div class="chip" style="width:${w}px;height:78px;padding:0;justify-content:center;font-size:${k < 2 ? 38 : 32}px;${k < 2 ? `background:${k ? O : B}` : 'background:#fff;color:#59626d;font-weight:600'}">${n}</div>`, x, 226, t => { const u = spring(P(t, a - .1, 1)); return { o: P(t, a - .1, .18), y: (1 - u) * 44 } }); return x + w + 14 }, X)
el(7, `<div class="win" style="width:1302px;height:252px;padding:45px 34px 0"><pre style="font-size:25px;line-height:1.5"><span style="color:#8b95a1">// your own shop: PHP, Node.js, Python or Go</span>
await shop.<b style="color:#9cc0ec">make</b>({ order: <span style="color:#f3bd8c">'A-1042'</span>, email: <span style="color:#f3bd8c">'defne@kahve.example'</span>,
  package: <span style="color:#f3bd8c">'Starter'</span>, domain: <span style="color:#f3bd8c">'shop.example'</span>, app: <span style="color:#f3bd8c">'wordpress'</span> })
res.redirect(await shop.<b style="color:#9cc0ec">link</b>(<span style="color:#f3bd8c">'A-1042'</span>))</pre></div>`, X, 336, t => { const u = spring(P(t, W.shop - .1, 1.2)); return { o: P(t, W.shop - .1, .2), y: (1 - u) * 70 } })
el(7, '<div class="tag" style="background:#2f8159;color:#fff">API + SDK</div>', X + 1084, 350, t => { const u = spring(P(t, W.api - .05, 1)); return { o: P(t, W.api - .05, .2), s: lerp(.6, 1, u) } })
el(7, '<div class="card" style="width:400px;height:300px;padding:30px 32px;font-size:38px;background:#fcefe0">Order A-1042<small style="font-size:27px;margin-top:10px">shop.example</small><small style="font-size:27px">Package Starter</small><small style="font-size:27px">defne@kahve.example</small><small style="font-size:27px;color:#2f8159">Paid</small></div>', X, 640, t => { const u = spring(P(t, W.order - .1, 1.1)); return { o: P(t, W.order - .1, .2), x: (1 - u) * -80 } })
el(7, `<div style="width:58px;height:6px;border-radius:3px;background:${B}"></div>`, X + 414, 787, t => ({ sx: out(P(t, W.made - .45, .5)), left: 1, x: 0 }))
el(7, '<div class="card" style="width:816px;height:300px"></div>', X + 486, 640, t => { const u = spring(P(t, W.made - .25, 1.1)); return { o: P(t, W.made - .25, .2), x: (1 - u) * 60 } })
;['Account', 'Website', 'WordPress', 'Letter for the customer'].forEach((n, k) => el(7, `<div style="display:flex;align-items:center;gap:18px;font-size:34px;font-weight:700;color:#272b31;white-space:nowrap"><svg viewBox="0 0 24 24" width="42" height="42"><circle cx="12" cy="12" r="11" fill="#2f8159"/><path d="M6.800 12.400 10.400 16 17.300 8.800" fill="none" stroke="#fff" stroke-width="2.500" stroke-linecap="round" stroke-linejoin="round"/></svg>${n}</div>`, X + 520 + k % 2 * 270, 672 + Math.floor(k / 2) * 74, show(W.made - .1 + k * .24, 20, .6)))
el(7, `<div class="chip" style="background:${B};width:300px;height:84px;padding:0;justify-content:center;font-size:34px">Open panel</div>`, X + 520, 832, t => { const d = Math.sin(Math.PI * P(t, W.press + .4, .28)); return { o: P(t, W.made + 1.0, .3), s: 1 - .07 * d } })
el(7, '<div class="win" style="width:1000px;height:625px"><img src="img/light-customer.jpg"></div>', X + 302, 330, t => { const u = spring(P(t, W.press + .62, 1.2)); return { o: P(t, W.press + .62, .18), s: lerp(.35, 1, u), y: (1 - u) * 240, x: (1 - u) * -130 } })
el(7, '<svg width="64" height="64" viewBox="0 0 24 24"><path d="M5 2.500 19.500 13.200 12.900 14.100 16.300 21 13.300 22.400 10 15.500 5 20Z" fill="#272b31" stroke="#fff" stroke-width="1.600" stroke-linejoin="round"/></svg>', X + 700, 866, t => { const u = io(P(t, W.press - .35, .7)); return { o: P(t, W.press - .35, .2) * (1 - P(t, W.press + .75, .2)), x: (1 - u) * 330, y: (1 - u) * 150 } })

// ---- 8 ways: pages, terminal, one line
el(8, '<h1>Fly it your way</h1>', X, 90, show(Q.ways.at - .3))
el(8, '<div class="win" style="width:860px;height:537px"><img src="img/light-site.jpg"></div>', X, 226, t => { const u = spring(P(t, W.click - .1, 1.2)); return { o: P(t, W.click - .1, .2), y: (1 - u) * 90 } })
el(8, `<div class="win" style="width:900px;height:430px;padding:26px 30px"><pre style="font-size:15.6px;line-height:1.36">${window.TUI}</pre></div>`, X + 290, 470, t => { const u = spring(P(t, W.term - .1, 1.2)); return { o: P(t, W.term - .1, .2), y: (1 - u) * 90 } })
el(8, '<div class="win" style="width:1020px;height:150px;padding:28px 34px;background:#1a1d21"><pre style="font-size:29px"><span style="color:#77818e">$ </span><span id="typed"></span><span id="caret" style="background:#f3bd8c"> </span></pre><pre id="done" style="font-size:27px;color:#86d1a8">● Done.</pre></div>', X + 40, 846, t => { const u = spring(P(t, W.line - .1, 1.2)); return { o: P(t, W.line - .1, .2), y: (1 - u) * 90 } })
const LINE = 'gockpit sites add shop.example --app wordpress'

// ---- 9 end
el(9, '<h1 style="font-size:210px">Gockpit</h1>', X, 300, show(Q.end.at - .35, 60, 1.2))
el(9, '<h2 style="font-size:62px;font-weight:700;color:#272b31">The pilot’s seat is yours.</h2>', X + 8, 552, show(W.seat - .1))
el(9, '<div class="small" style="font-size:24px">Independent project, not affiliated with cPanel, Plesk or the billing programs shown.<br>Voice and effects: elevenlabs.io</div>', X + 8, 950, show(Q.end.end + .2))

// ---- the sky and what is in it
const NS = 'http://www.w3.org/2000/svg', S = document.querySelector('#sky'), F = document.querySelector('#front')
const cloud = 'M0 24A24 24 0 0 1 24 0 34 34 0 0 1 88-8 26 26 0 0 1 130 10 20 20 0 0 1 134 49H24A25 25 0 0 1 0 24Z'
S.innerHTML = `<defs><linearGradient id="g" x1="0" y1="0" x2="0" y2="1"><stop id="g0"/><stop id="g1" offset="1"/></linearGradient><radialGradient id="hl"><stop offset="0" stop-color="#ffd9ae" stop-opacity=".9"/><stop offset="1" stop-color="#ffd9ae" stop-opacity="0"/></radialGradient></defs><rect width="1920" height="1080" fill="url(#g)"/><g id="stars" fill="#edeff2">${Array.from({ length: 90 }, (_, i) => `<circle cx="${1920 * seed(i)}" cy="${760 * seed(i + 200)}" r="${1 + 2 * seed(i + 400)}"/>`).join('')}</g><circle id="halo" r="560" fill="url(#hl)"/><circle id="sun" r="190" fill="#f6b979"/><path id="moon" fill="#e6ebf1" d="M0-74A74 74 0 1 0 74 0 58 58 0 0 1 0-74Z"/><g id="far"></g><g id="mid"></g><g id="sea2"></g><g id="sea1"></g>`
F.innerHTML = '<g id="rope"></g><g id="plane"></g><g id="near"></g>'
const g = id => document.getElementById(id), T = (e, s) => e.setAttribute('transform', s)
const field = (id, n, y0, y1, s0, s1, op) => { const e = g(id); e.innerHTML = Array.from({ length: n }, () => `<path d="${cloud}"/>`).join(''); return [...e.children].map((p, i) => { p.setAttribute('opacity', op * (.7 + .3 * seed(i * 7 + n))); return { p, x: 2500 * (i + seed(i + n)) / n, y: lerp(y0, y1, seed(i * 3 + n)), s: lerp(s0, s1, seed(i * 5 + n)) } }) }
const far = field('far', 9, 60, 640, .7, 1.3, .55), mid = field('mid', 6, 90, 700, 1.5, 2.3, .6), near = field('near', 4, 240, 900, 5, 7, .9)
const sea = (id, y, r, k) => { let d = ''; for (let i = 0; i < 34; i++) { const R = r * (.8 + .5 * seed(i + k)); d += `<circle cx="${i * 92}" cy="${y + 26 * seed(i * 2 + k)}" r="${R}"/>` } g(id).innerHTML = d + `<rect x="-200" y="${y}" width="3600" height="400"/>` }
sea('sea2', 1010, 78, 3); sea('sea1', 1062, 74, 9)

// ---- the plane: the squirrel of the logo, drawn around (32, 38), with parts that move
const C = { fur: '#eba25f', deep: '#d4843c', cream: '#f9e0c2', dark: '#272b31', blue: '#5b8fd0', navy: '#3a6ea5' }
g('plane').innerHTML = `<g id="tail"><path fill="${C.deep}" d="M27 41.500C13 41.500 4 33.500 4 22 4 13 9.500 7 16 7 21 7 24.300 10.500 23.300 14.300 22.500 17.300 19.500 17.200 18.800 20.300 17.900 25 21.500 29 27.500 31.500Z"/><path fill="none" stroke="${C.fur}" stroke-width="2.600" stroke-linecap="round" d="M16.800 11.200C11.500 11.600 8.800 16.300 9.100 22 9.500 28.500 13.500 33 19 35"/></g>
<path id="scarf" fill="#d9583f"/>
<g id="paw"><path d="M48.500 40Q54 34 55.500 27" stroke="${C.deep}" stroke-width="4.600" stroke-linecap="round" fill="none"/><circle cx="55.700" cy="25.800" r="3" fill="${C.cream}"/></g>
<g id="head"><g transform="translate(39 29.300) scale(1.100)"><path fill="${C.deep}" d="M-9.800-4C-12.200-8-11.800-13.500-9.600-15.600-6.400-14.600-4.300-11.500-4-8ZM9.800-4C12.200-8 11.800-13.500 9.600-15.600 6.400-14.600 4.300-11.500 4-8Z"/><path fill="${C.fur}" d="M0-10.500C7-10.500 11.600-5.600 11.600.6 11.600 7 6.500 11 0 11S-11.600 7-11.600.6C-11.600-5.600-7-10.500 0-10.500Z"/>
<g id="face"><path fill="${C.cream}" d="M0 2.200C2.400.6 6.600 1.800 6.600 5.600 6.600 9.200 3.600 11 0 11S-6.600 9.200-6.600 5.600C-6.600 1.800-2.400.6 0 2.200Z"/><g fill="${C.dark}"><circle cx="-5.300" cy="-1.200" r="2.200"/><circle cx="5.300" cy="-1.200" r="2.200"/></g><g id="glint" fill="#fff"><circle cx="-4.600" cy="-2" r=".7"/><circle cx="6" cy="-2" r=".7"/></g><g id="lids"><circle cx="-5.300" cy="-1.200" r="2.500" fill="${C.fur}"/><circle cx="5.300" cy="-1.200" r="2.500" fill="${C.fur}"/><path d="M-7.500-1q2.200 1.500 4.400 0M3.100-1q2.200 1.500 4.400 0" fill="none" stroke="${C.dark}" stroke-width=".9" stroke-linecap="round"/></g>
<path fill="${C.dark}" d="M-1.700 2.600H1.700Q2.200 2.600 1.900 3.100L.6 4.800Q0 5.400-.6 4.800L-1.900 3.100Q-2.200 2.600-1.700 2.600Z"/><path fill="#fff" d="M-1.500 6.200H1.500V8.700Q1.500 9.300.9 9.300H-.9Q-1.500 9.300-1.500 8.700Z"/></g>
<path d="M-10.800-3.500Q0-11.500 10.800-3.500" fill="none" stroke="${C.dark}" stroke-width="1.900"/><g fill="#cfe1f4" stroke="${C.dark}" stroke-width="1.300"><rect x="-7.400" y="-9.800" width="6.700" height="5" rx="2.300"/><rect x=".7" y="-9.800" width="6.700" height="5" rx="2.300"/></g><path d="M-6-8l1.800-.7M2.100-8l1.800-.7" stroke="#fff" stroke-width=".9" stroke-linecap="round"/></g></g>
<path fill="${C.navy}" d="M3.500 33H9.500Q11 33 11.800 34.300L16 42H8Z"/><path fill="${C.blue}" d="M5.500 41.500Q5.500 40 7 40H45C54 40 59 43 59 47.500S54 55.500 45 55.500H33C19 55.500 8.500 50.500 5.500 41.500Z"/><path fill="#7fabdf" d="M9 42.200H45Q50 42.200 53 43.600 50 43.300 45 43.400H12Q9.600 43.400 9 42.200Z"/><path fill="${C.navy}" d="M53 41.500Q59 43.300 59 47.500T53 53.700Z"/>
<path id="wing" fill="${C.navy}"/>
<ellipse cx="61" cy="47.500" rx="1.900" ry="11.500" fill="#dfe8f2" opacity=".42"/><path id="blade" fill="#7d8995" d="M61.200 36.500Q63.500 42 62 47.500T61.200 58.500Q58.800 53 60.300 47.500T61.200 36.500Z"/><circle cx="60" cy="47.500" r="2.500" fill="${C.fur}"/>`

// the seat of the plane at every stop: [x, y, scale]
const SEAT = [[1420, 520, 8.2], [1520, 560, 6.6], [1530, 520, 6.4], [1600, 760, 4.8], [1570, 470, 5.8], [1520, 450, 6.2], [1620, 770, 4.8], [1655, 470, 4.6], [1610, 420, 5.2], [1430, 510, 8.4]]
function plane(t, night) {
  const c = cam(t); let i = Math.min(SEAT.length - 1, Math.floor(c)), u = c - i, a = SEAT[i], b = SEAT[Math.min(i + 1, SEAT.length - 1)]
  let x = lerp(a[0], b[0], u), y = lerp(a[1], b[1], u), s = lerp(a[2], b[2], u), r = 0
  for (let k = 1; k < ids.length; k++) { const v = P(t, go[k] - .1, MV + .5); if (v > 0 && v < 1) { const h = Math.sin(Math.PI * v); x += (k % 2 ? -1 : 1) * 60 * Math.sin(2 * Math.PI * v); y -= (k % 2 ? 1 : -.7) * 95 * h; r += (k % 2 ? 9 : -9) * Math.sin(2 * Math.PI * v) } }
  if (t < 2.3) { const v = out(t / 2.3); x = lerp(-420, x, v); y = lerp(860, y, v) - 190 * Math.sin(Math.PI * v); s = lerp(5, s, v); r = lerp(-16, 0, v) } // from the lower left across the title
  const heavy = spring(P(t, W.rest + .1, 1.4)) * (1 - io(P(t, go[6], .5)))
  y += 9 * Math.sin(t * 1.55) + 5 * Math.sin(t * 2.7 + 1) + heavy * 12; r += 1.3 * Math.sin(t * 1.1)
  const e = t - (Q.end.end + 1.1); if (e > 0) { const v = Math.pow(cl(e / 2.6), 2.2); x += v * 900; y -= v * 760; r -= 14 * io(e / 1.2); s *= 1 - .35 * v }
  T(g('plane'), `translate(${x.toFixed(2)} ${y.toFixed(2)}) rotate(${r.toFixed(3)}) scale(${s.toFixed(4)}) translate(-32 -38)`)
  const wave = Math.max(io(P(t, 2.5, .4)) * (1 - io(P(t, Q.meet.at + 1.9, .4))), io(P(t, W.seat - .1, .4)))
  T(g('blade'), `translate(0 47.5) scale(1 ${(Math.cos(t * 41)).toFixed(3)}) translate(0 -47.5)`)
  T(g('tail'), `rotate(${(3.2 * Math.sin(t * 2.1) + 1.4 * Math.sin(t * 5.3)).toFixed(2)} 25 40)`)
  const roll = Math.max(-1, Math.min(1, r / 9)); g('wing').setAttribute('d', `M24.500 46.300H41Q43.500 46.300 42.600 48.600L${37.500 + roll} ${59.300 + 3 * roll}Q36.700 ${61 + 3 * roll} 34.900 ${61 + 3 * roll}H29Q27 ${61 + 3 * roll} 26.600 ${59 + 3 * roll}L22.800 48.600Q22 46.300 24.500 46.300Z`)
  const front = P(t, Q.end.at - .4, .5), ahead = t < 2.3 ? 1 : -1, look = lerp(ahead * (1.1 + .25 * Math.sin(t * .7)), 0, front); T(g('face'), `translate(${look.toFixed(2)} ${(.25 * Math.sin(t * .9)).toFixed(2)})`)
  T(g('head'), `rotate(${(1.8 * Math.sin(t * 1.3 + 1) - r * .35).toFixed(2)} 39 40) translate(0 ${(.35 * Math.sin(t * 3.1)).toFixed(2)})`)
  g('lids').style.display = [3.1, 7.4, 11.9, 16.2, 21.8, 26.5, 31, 35.7, 40.9, 46.1, 51.3, 56.4, 60.8, 66, 71.2, 75, 79.3, 84.1, 88.6, 93.2, 98.4, 103.1, 108.7, 113.9, 118.5, 123.2].some(k => t > k && t < k + .13) ? '' : 'none'
  const w = k => Math.sin(t * 7 + k * 1.1) * k * .45; g('scarf').setAttribute('d', `M33 38.500Q26 ${36.500 + w(1)} 20 ${38 + w(2)}T7 ${36.500 + w(3)}L6 ${32.800 + w(3)}Q13 ${32.500 + w(2.500)} 20 ${34 + w(2)}T33 34Z`)
  g('paw').style.display = wave > .01 ? '' : 'none'; T(g('paw'), `rotate(${((1 - wave) * 70 + 12 * Math.sin(t * 9) * wave).toFixed(2)} 48.500 41)`)
  // what it carries in the scene about memory
  const h = REST.all * MB, part = REST.own * MB * spring(P(t, W.own - .1, 1)), o = P(t, W.rest, .15), d = (1 - spring(P(t, W.rest, 1.1))) * -70, off = P(t, go[6], .45), bx = x, top = y + 21 * s + 72 + d
  g('rope').innerHTML = o > 0 && off < 1 ? `<g opacity="${o * (1 - off)}" transform="translate(${off * -260} ${off * 200}) rotate(${(1.6 * Math.sin(t * 1.9)).toFixed(2)} ${bx} ${top - 72 - d})"><path d="M${bx - 78} ${top - 102 - d}V${top + 2}M${bx + 78} ${top - 102 - d}V${top + 2}" stroke="#9cc0ec" stroke-width="5"/><clipPath id="hold"><rect x="${bx - 118}" y="${top}" width="236" height="${h}" rx="20"/></clipPath><g clip-path="url(#hold)"><rect x="${bx - 118}" y="${top}" width="236" height="${h}" fill="#eba25f"/><rect x="${bx - 118}" y="${top + h - part}" width="236" height="${part + 1}" fill="#6f9fd6"/></g><text x="${bx}" y="${top + (h - part) / 2 + 17}" text-anchor="middle" font-family="G" font-weight="800" font-size="50" fill="#272b31">${REST.all} MB</text><text x="${bx}" y="${top + h + 56}" text-anchor="middle" font-family="G" font-weight="700" font-size="38" fill="#edeff2">Gockpit</text><text x="${bx}" y="${top + h + 86}" text-anchor="middle" font-family="G" font-weight="600" font-size="22" fill="#abb3be">measured · 1 GB recommended</text></g>` : ''
}

window.renderAt = t => {
  const c = cam(t), k = sky(t), way = t * 46 + c * 900
  const ni = io((k.n - .38) / .24); document.body.style.setProperty('--ink', mix('#272b31', '#edeff2', ni)); document.body.style.setProperty('--dim', mix('#59626d', '#abb3be', ni))
  g('g0').setAttribute('stop-color', k.top); g('g1').setAttribute('stop-color', k.low); g('stars').setAttribute('opacity', k.n)
  T(g('stars'), `translate(${(-way * .02).toFixed(1)} 0)`)
  const set = io(P(t, dusk - .2, 1.8)), rise = io(P(t, day, 2.6)), sx = lerp(1330, 1290, rise) - way * .004, sy = lerp(lerp(330, 1330, set), 520, rise)
  T(g('sun'), `translate(${sx} ${sy})`); T(g('halo'), `translate(${sx} ${sy})`); g('halo').setAttribute('opacity', 1 - k.n * .9)
  T(g('moon'), `translate(${1130} ${lerp(lerp(-220, 190, set), -260, io(P(t, day - .2, 1.4)))})`)
  for (const [f, v] of [[far, .16], [mid, .34], [near, 1.35]]) for (const q of f) { const span = f == near ? 5200 : 2500, x = ((q.x * (span / 2500) - way * v) % span + span) % span - (f == near ? 1200 : 330); T(q.p, `translate(${x.toFixed(1)} ${q.y.toFixed(1)}) scale(${q.s.toFixed(3)})`) }
  let fast = 0; for (let i = 1; i < ids.length; i++) fast = Math.max(fast, Math.sin(Math.PI * P(t, go[i], MV))); g('near').setAttribute('opacity', (fast * .5).toFixed(3))
  for (const [id, f] of [['far', k.cloud], ['mid', k.cloud], ['near', k.cloud], ['sea2', mix(k.sea, k.cloud, .35)], ['sea1', k.sea]]) g(id).setAttribute('fill', f)
  T(g('sea2'), `translate(${(-(way * .5) % 920 - 60).toFixed(1)} 0)`); T(g('sea1'), `translate(${(-(way * .8) % 920 - 60).toFixed(1)} 0)`)
  for (const [i, e] of st.entries()) { const x = (i - c) * 1920; e.style.display = Math.abs(x) < 1900 ? '' : 'none'; e.style.transform = `translateX(${x.toFixed(2)}px)` }
  for (const [e, f, i] of L) { if (st[i].style.display == 'none') continue; const r = f(t); e.style.opacity = r.o ?? 1; if (r.left) e.style.transformOrigin = '0 50%'; e.style.transform = `translate(${(r.x || 0).toFixed(2)}px,${(r.y || 0).toFixed(2)}px) rotate(${(r.r || 0).toFixed(3)}deg) scale(${(r.s ?? 1) * (r.sx ?? 1)},${r.s ?? 1})`; if (r.grow !== undefined) for (const b of e.querySelectorAll('i')) b.style.transform = `scaleX(${r.grow})` }
  const p = pos(t); vs.forEach((e, i) => { const d = i - p, near = Math.max(0, 1 - Math.abs(d)); e.style.transform = `translateX(${(lerp(0, 1, 1) * 381 + d * 134).toFixed(2)}px) scale(${1 + .16 * near})`; e.style.background = mix('#ffffff', '#eba25f', near); e.style.color = mix('#59626d', '#272b31', near) })
  const dk = io(P(t, W.dark, 1.1)); for (const e of darks) e.style.clipPath = `inset(0 0 0 ${(1 - dk) * 100}%)`
  for (const [e, a] of lines) e.setAttribute('stroke-dashoffset', 1 - io(P(t, a, .6)))
  const n = Math.floor(P(t, W.line + .15, 1.25) * LINE.length); g('typed').textContent = LINE.slice(0, n); g('caret').style.opacity = n < LINE.length || t % 1 < .55 ? 1 : 0; g('done').style.opacity = P(t, W.line + 1.7, .15)
  plane(t, k.n)
}
window.ready = Promise.all([document.fonts.load('800 40px G'), document.fonts.load('600 40px G'), ...[...document.images].map(i => i.decode())]).then(() => renderAt(0))
