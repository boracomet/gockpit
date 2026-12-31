// The film of Gockpit. Every picture is computed from its time, so it comes out the same each time: renderAt(seconds).
const Q = window.Q, W = Q.w, ids = ['meet', 'parts', 'run', 'feel', 'memory', 'people', 'ways', 'end']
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
  [0, '#d5e4f5', '#fdf0e0', '#ffffff', '#c3d7ee', 0], [Q.parts.at, '#cfe1f4', '#f6f3ee', '#ffffff', '#bcd3ec', 0], [Q.run.end, '#c6dbf1', '#eef3f8', '#ffffff', '#b4cde9', 0],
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
el(1, '<h1>Everything a server needs</h1>', X, 110, swap(Q.parts.at - .3, W.one - .35))
el(1, '<h1>One program looks after it</h1>', X, 110, show(W.one - .05))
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

// ---- 3 feel: the two layouts people know, then the lights go out
el(3, '<h1>Feels like home</h1>', X, 96, show(Q.feel.at - .3))
const look = (img, x, y, a, tag, ty) => { const e = el(3, `<div class="win" style="width:760px;height:475px"><img src="img/${img}-home.jpg"><div class="dark"><img src="img/${img}d-home.jpg"></div></div>`, x, y, t => { const u = spring(P(t, a, 1.2)); return { o: P(t, a, .25), y: (1 - u) * 110, r: (1 - u) * 4 } })
  el(3, `<div class="tag">${tag}</div>`, x + 26, y + ty, t => { const u = spring(P(t, a + .4, 1)); return { o: P(t, a + .4, .2), s: lerp(.7, 1, u) } }); return e.querySelector('.dark') }
const darks = [look('cp', X, 262, W.cp - .3, 'arranged like cPanel', -32), look('pl', X + 330, 540, W.pl - .15, 'arranged like Plesk', -32)]

// ---- 4 memory: clouds that carry what each one asks for
el(4, '<h1>Now, memory</h1>', X, 96, show(Q.memory.at - .3))
el(4, '<h2>The least each one asks for</h2>', X + 4, 204, show(Q.memory.at + .5))
const MB = .2148, C2 = 'M0 60A44 44 0 0 1 44 14 62 62 0 0 1 160-6 48 48 0 0 1 244 20 38 38 0 0 1 246 96H44A40 40 0 0 1 0 60Z'
const load = (x, a, name, parts, sink) => { // a cloud, two ropes and what hangs on them
  let y = 0; const w = 236, sub = parts.map(([mb, txt, bg, when]) => { const h = mb * MB, r = { h, y, txt, bg, when, mb }; y += h + 8; return r })
  const drop = t => sub.reduce((s, p) => s + sink * p.mb / 2048 * spring(P(t, p.when, 1.5)), 0)
  el(4, `<svg width="300" height="130" viewBox="-6 -24 300 130" style="overflow:visible"><path d="${C2}" fill="#77818e"/><path d="M48 92V150M236 92V150" stroke="#77818e" stroke-width="5"/></svg>`, x - 30, 330, t => { const u = spring(P(t, a - .5, 1.2)); return { o: P(t, a - .5, .25), y: (1 - u) * -60 + drop(t) + 4 * Math.sin(t * 1.3 + x) } })
  sub.forEach(p => el(4, `<div class="block" style="width:${w}px;height:${p.h}px;background:${p.bg};font-size:${p.h > 150 ? 52 : 40}px;text-align:center;line-height:1.1">${p.txt}</div>`, x, 476 + p.y, t => { const u = spring(P(t, p.when, 1.1)); return { o: P(t, p.when, .15), y: (1 - u) * -90 + drop(t) + 4 * Math.sin(t * 1.3 + x) } }))
  el(4, `<div style="width:300px;text-align:center;font-size:38px;font-weight:700">${name}</div>`, x - 32, 284, show(a - .4)) }
load(X + 60, W.mcp, 'cPanel', [[2048, '2 GB', '#b0b8c2', W.mcp + .75]], 40)
load(X + 460, W.mpl, 'Plesk', [[1024, '1 GB', '#b0b8c2', W.mpl + .55], [1024, '<span>1 GB<br><span style="font-size:32px;font-weight:700">swap</span></span>', 'repeating-linear-gradient(135deg,#8b95a1 0 14px,#7d8793 14px 28px)', W.swap + .1]], 40)
el(4, '<div class="small" style="width:1060px;font-size:22px">cPanel &amp; WHM and Plesk Obsidian for Linux: minimum RAM in their own documentation, 31 December 2026. Gockpit: our own test in a container with 512 MB and no swap, Debian 12, with nginx, MariaDB and WordPress.</div>', X, 985, show(W.mcp + 1))
el(4, `<div style="font-size:44px;font-weight:800;color:#f3bd8c;white-space:nowrap">The panel itself: 58 MB</div>`, 1330, 226, show(W.wp + 1.2))

// ---- 5 people: from you to resellers to their customers, and to more servers
el(5, '<h1>Your customers fly along</h1>', X, 96, show(Q.people.at - .3))
const wire = el(5, '<svg width="1200" height="800" viewBox="0 0 1200 800" fill="none" stroke="#3a6ea5" stroke-width="5" stroke-linecap="round"></svg>', X, 230, () => ({}))
const lines = [], join = (d, a) => { const p = document.createElementNS('http://www.w3.org/2000/svg', 'path'); p.setAttribute('d', d); p.setAttribute('pathLength', 1); p.setAttribute('stroke-dasharray', '1 1'); wire.append(p); lines.push([p, a]) }
const person = (x, y, w, a, name, sub, bars, c) => el(5, `<div class="card" style="width:${w}px;${c || ''}">${name}<small>${sub}</small>${bars.map(b => `<div class="bar"><i data-v="${b}" style="width:${b}%"></i></div>`).join('')}</div>`, X + x, 230 + y, t => { const u = spring(P(t, a, 1.1)); return { o: P(t, a, .2), y: (1 - u) * 46, grow: out(P(t, W.lim + .1, 1.1)) } })
join('M330 66H430', W.acc - .1); join('M330 66C390 66 370 246 430 246', W.acc); join('M165 130V432', W.res); join('M330 490H430', W.res + .45); join('M330 490C390 490 370 610 430 610', W.res + .6)
person(0, 10, 330, Q.people.at + .1, 'You', 'the administrator', [], 'background:#e3edf8')
person(430, 0, 330, W.acc - .05, 'Defne', 'customer', [60, 34]); person(430, 180, 330, W.acc + .15, 'Kaan', 'customer', [30, 72])
person(0, 432, 330, W.res, 'Ege', 'reseller, with a share of his own'.replace('his', 'their'), [], 'background:#fcefe0')
person(430, 424, 330, W.res + .5, 'Ada', 'customer of Ege', [45, 20]); person(430, 604, 330, W.res + .65, 'Mert', 'customer of Ege', [80, 55])
;[0, 1, 2].forEach(k => el(5, `<div class="card" style="width:270px;height:150px;padding:20px 24px"><svg viewBox="0 0 24 24" width="52" height="52" fill="none" stroke="${[B, O, '#2f8159'][k]}" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="${ICON.server}"/></svg><div style="font-size:29px;margin-top:6px">${['panel', 'web-2', 'web-3'][k]}<span style="float:right;width:14px;height:14px;border-radius:7px;background:#2f8159;margin-top:10px"></span></div></div>`, X + 830, 240 + k * 180, t => { const a = k ? W.srv + .1 + k * .28 : Q.people.at + .3, u = spring(P(t, a, 1.1)); return { o: P(t, a, .2), x: (1 - u) * 60 } }))

// ---- 6 ways: pages, terminal, one line
el(6, '<h1>Fly it your way</h1>', X, 90, show(Q.ways.at - .3))
el(6, '<div class="win" style="width:860px;height:537px"><img src="img/light-site.jpg"></div>', X, 226, t => { const u = spring(P(t, W.click - .1, 1.2)); return { o: P(t, W.click - .1, .2), y: (1 - u) * 90 } })
el(6, `<div class="win" style="width:900px;height:430px;padding:26px 30px"><pre style="font-size:15.6px;line-height:1.36">${window.TUI}</pre></div>`, X + 290, 470, t => { const u = spring(P(t, W.term - .1, 1.2)); return { o: P(t, W.term - .1, .2), y: (1 - u) * 90 } })
el(6, '<div class="win" style="width:1020px;height:150px;padding:28px 34px;background:#1a1d21"><pre style="font-size:29px"><span style="color:#77818e">$ </span><span id="typed"></span><span id="caret" style="background:#f3bd8c"> </span></pre><pre id="done" style="font-size:27px;color:#86d1a8">● Done.</pre></div>', X + 40, 846, t => { const u = spring(P(t, W.line - .1, 1.2)); return { o: P(t, W.line - .1, .2), y: (1 - u) * 90 } })
const LINE = 'gockpit sites add shop.example --app wordpress'

// ---- 7 end
el(7, '<h1 style="font-size:210px">Gockpit</h1>', X, 300, show(Q.end.at - .35, 60, 1.2))
el(7, '<h2 style="font-size:62px;font-weight:700;color:#272b31">The pilot’s seat is yours.</h2>', X + 8, 552, show(W.seat - .1))
el(7, '<div class="small" style="font-size:24px">Independent project, not affiliated with cPanel or Plesk.<br>Go gopher by Renée French, CC BY 4.0. Voice and effects: elevenlabs.io</div>', X + 8, 950, show(Q.end.end + .2))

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

// ---- the plane: the gopher of the logo in its cloud, with wings and a propeller. Drawn around (32, 40).
g('plane').innerHTML = `<g id="wings"><path d="M14 45 L-19 40.5Q-23.500 40.500-23 44.500 -22.500 48-18 48.500L14 51Z" fill="#3a6ea5"/><path d="M-19 40.500Q-23.500 40.500-23 44.500 -22.500 48-18 48.500L-12.500 48.900V41.400Z" fill="#eba25f"/><path d="M50 45 L83 40.500Q87.500 40.500 87 44.500 86.500 48 82 48.500L50 51Z" fill="#3a6ea5"/><path d="M83 40.500Q87.500 40.500 87 44.500 86.500 48 82 48.500L76.500 48.900V41.400Z" fill="#eba25f"/></g>
<g stroke="#4a5461" stroke-width="1.500"><path d="M24 53l-3 6M40 53l3 6"/></g><g fill="#4a5461"><ellipse cx="20.500" cy="60.500" rx="2.300" ry="3"/><ellipse cx="43.500" cy="60.500" rx="2.300" ry="3"/></g>
<path id="scarf" fill="#d9583f"/>
<path fill="#eba25f" d="M13.500 53V31a18.500 18.500 0 0 1 .3-3.300 4.400 4.400 0 1 1 7.500-11.800 18.500 18.500 0 0 1 21.400 0 4.400 4.400 0 1 1 7.500 11.800 18.500 18.500 0 0 1 .3 3.300v22Z"/>
<path d="M13.900 27.400Q32 14.500 50.100 27.400L50.300 23.600Q32 9.500 13.700 23.600Z" fill="#4a3527" opacity="0"/>
<g id="goggles"><path d="M15.200 22.800Q32 11.500 48.800 22.800" fill="none" stroke="#4a5461" stroke-width="2.600"/><g fill="#9cc0ec" stroke="#4a5461" stroke-width="1.700"><rect x="20.200" y="12.600" width="10.600" height="7.600" rx="3.600"/><rect x="33.200" y="12.600" width="10.600" height="7.600" rx="3.600"/></g><path d="M23 15l3-1M36 15l3-1" stroke="#fff" stroke-width="1.200" stroke-linecap="round"/></g>
<g id="eyes"><circle cx="23.800" cy="28.400" r="5.600" fill="#fff"/><circle cx="40.200" cy="28.400" r="5.600" fill="#fff"/><g id="pupils" fill="#272b31"><circle cx="24.600" cy="28.600" r="2.500"/><circle cx="39.400" cy="28.600" r="2.500"/></g></g><g id="lids" stroke="#b8763d" stroke-width="1.300" stroke-linecap="round" fill="#eba25f"><circle cx="23.800" cy="28.400" r="5.700" stroke="none"/><circle cx="40.200" cy="28.400" r="5.700" stroke="none"/><path d="M19.500 29.500q4.300 2.600 8.600 0M35.900 29.500q4.300 2.600 8.600 0" fill="none"/></g>
<path fill="#f7d3ac" d="M26.600 37a5.400 3.300 0 1 0 10.800 0 5.400 3.300 0 1 0-10.800 0"/><path fill="#272b31" d="M29.100 35a2.900 2 0 1 0 5.800 0 2.900 2 0 1 0-5.800 0"/><path fill="#fff" d="M29.600 39.400h2.100v4.200h-2.100ZM32.300 39.400h2.100v4.200h-2.100Z"/>
<g id="paw"><path d="M50 44Q56 36 57 28" stroke="#eba25f" stroke-width="5.500" stroke-linecap="round" fill="none"/><circle cx="57.200" cy="26.600" r="3.600" fill="#f7d3ac"/></g>
<path fill="#5b8fd0" d="M14.500 53.500a11.700 11.700 0 1 1 9.900-17.900 12 12 0 0 1 1.200 9.200 14 14 0 0 1 12.800 0 12 12 0 0 1 1.200-9.200 11.700 11.700 0 1 1 9.900 17.900Z"/><path fill="#7fabdf" d="M6.500 40.500a8 8 0 0 1 9.500-5.200q-5 .4-7 4.600ZM48.500 35.300a8 8 0 0 1 8.500 3.600q-4-2.600-8.500-3.600Z"/>
<g id="prop"><circle cx="32" cy="48.500" r="12.500" fill="#edf3fa" opacity=".34"/><g id="blades" fill="#f4f7fb" opacity=".62"><path d="M31 48.500Q28.800 41 32 36 35.200 41 33 48.500Z"/><path d="M31 48.500Q28.800 41 32 36 35.200 41 33 48.500Z" transform="rotate(120 32 48.500)"/><path d="M31 48.500Q28.800 41 32 36 35.200 41 33 48.500Z" transform="rotate(240 32 48.500)"/></g><circle cx="32" cy="48.500" r="3.300" fill="#eba25f"/><circle cx="31.100" cy="47.500" r="1" fill="#fff" opacity=".7"/></g>`

// the seat of the plane at every stop: [x, y, scale]
const SEAT = [[1470, 520, 8.1], [1530, 560, 6.8], [1540, 520, 6.6], [1560, 500, 6.6], [1520, 470, 6.4], [1610, 760, 5], [1590, 420, 5.6], [1440, 510, 8.4]]
function plane(t, night) {
  const c = cam(t); let i = Math.min(SEAT.length - 1, Math.floor(c)), u = c - i, a = SEAT[i], b = SEAT[Math.min(i + 1, SEAT.length - 1)]
  let x = lerp(a[0], b[0], u), y = lerp(a[1], b[1], u), s = lerp(a[2], b[2], u), r = 0
  for (let k = 1; k < ids.length; k++) { const v = P(t, go[k] - .1, MV + .5); if (v > 0 && v < 1) { const h = Math.sin(Math.PI * v); x += (k % 2 ? -1 : 1) * 60 * Math.sin(2 * Math.PI * v); y -= (k % 2 ? 1 : -.7) * 95 * h; r += (k % 2 ? 9 : -9) * Math.sin(2 * Math.PI * v) } }
  if (t < 2.3) { const v = out(t / 2.3); x = lerp(-420, x, v); y = lerp(860, y, v) - 190 * Math.sin(Math.PI * v); s = lerp(5, s, v); r = lerp(-16, 0, v) } // from the lower left across the title
  const heavy = spring(P(t, W.m512 + .1, 1.4)) * (1 - io(P(t, go[5], .5)))
  y += 9 * Math.sin(t * 1.55) + 5 * Math.sin(t * 2.7 + 1) + heavy * 12; r += 1.3 * Math.sin(t * 1.1)
  const e = t - (Q.end.end + 1.1); if (e > 0) { const v = Math.pow(cl(e / 2.6), 2.2); x += v * 900; y -= v * 760; r -= 14 * io(e / 1.2); s *= 1 - .35 * v }
  T(g('plane'), `translate(${x.toFixed(2)} ${y.toFixed(2)}) rotate(${r.toFixed(3)}) scale(${s.toFixed(4)}) translate(-32 -40)`)
  T(g('blades'), `rotate(${(t * 1190) % 360} 32 48.5)`); T(g('wings'), `translate(0 ${.35 * Math.sin(t * 3)}) `)
  const lookX = t < 2.3 ? 1.6 : -1.7 + .5 * Math.sin(t * .7), lookY = .3 + .5 * Math.sin(t * .9), front = P(t, Q.end.at - .4, .5); T(g('pupils'), `translate(${lerp(lookX, 0, front).toFixed(2)} ${lerp(lookY, .2, front).toFixed(2)})`)
  const bl = [3.1, 7.4, 11.9, 16.2, 21.8, 26.5, 31, 35.7, 40.9, 46.1, 51.3, 56.4, 60.8, 66, 70.2].some(k => t > k && t < k + .13); g('lids').style.display = bl ? '' : 'none'
  const w = k => Math.sin(t * 7 - k * 1.1) * k * .55; g('scarf').setAttribute('d', `M44 41Q54 ${33 + w(1)} 61 ${35 + w(2)}T75 ${31 + w(3)}L77 ${36 + w(3)}Q69 ${36 + w(2.500)} 62 ${40 + w(2)}T46 48Z`)
  const wave = Math.max(io(P(t, 2.5, .4)) * (1 - io(P(t, Q.meet.at + 1.9, .4))), io(P(t, W.seat - .1, .4))); g('paw').style.display = wave > .01 ? '' : 'none'; T(g('paw'), `rotate(${(1 - wave) * 60 + 11 * Math.sin(t * 9) * wave} 50 46)`)
  // what it carries in the scene about memory
  const h = 512 * MB, o = P(t, W.m512, .15), d = (1 - spring(P(t, W.m512, 1.1))) * -70, off = P(t, go[5], .45), bx = x, by = y + 26 * s * .82
  g('rope').innerHTML = o > 0 && off < 1 ? `<g opacity="${o * (1 - off)}" transform="translate(${off * -260} ${off * 200}) rotate(${(1.6 * Math.sin(t * 1.9)).toFixed(2)} ${bx} ${by})"><path d="M${bx - 78} ${by - 30}V${by + 74 + d}M${bx + 78} ${by - 30}V${by + 74 + d}" stroke="#9cc0ec" stroke-width="5"/><rect x="${bx - 118}" y="${by + 72 + d}" width="236" height="${h}" rx="20" fill="#eba25f"/><text x="${bx}" y="${by + 72 + d + h / 2 + 17}" text-anchor="middle" font-family="G" font-weight="800" font-size="50" fill="#272b31">512 MB</text><text x="${bx}" y="${by + 72 + d + h + 56}" text-anchor="middle" font-family="G" font-weight="700" font-size="38" fill="#edeff2">Gockpit</text><text x="${bx}" y="${by + 72 + d + h + 98}" text-anchor="middle" font-family="G" font-weight="600" font-size="28" fill="#abb3be" opacity="${P(t, W.wp, .4)}">with WordPress and MariaDB</text></g>` : ''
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
