# The landing page of Gockpit

`index.html` and the files beside it are the finished page. Any server for static files can show it, for example
`python3 -m http.server -d site 8000`. It loads nothing from other addresses, sets no cookies and needs no build on the server.
A file opened directly (`file://`) does not work, because browsers do not load modules that way. Do not upload `source/`.

## Change it

    cd site/source
    npm ci
    node build.mjs        # writes index.html, style.css, first.js, page.js and scenes.js one folder up
    node stills.mjs       # new still pictures in img/, after a change of a scene (needs Google Chrome)

- `page.html`: all texts, each as `{{t "English" "Türkçe"}}`, attributes as `{{a "English" "Türkçe"}}`.
- `style.css`, `page.js` (language, light, film, start of the scenes), `first.js` (language and light before the first paint).
- `flight.js`, `shelf.js`, `weight.js`, `share.js`: the four scenes. `pilot.js` is the squirrel of the logo, `kit.js` colours, light and
  shapes, `scenes.js` the stage that draws whatever can be seen. `node build.mjs why` lists what fills the bundle.
- What is ready and what is not stands in `docs/features.md`. Change the list on the page, and its date, together with it.

## gockpit.com

The live site runs Pursae, and the page is its theme there. `node theme.mjs OUT ADDRESS-OF-THE-FILM` makes the theme from the same
`page.html`; count `theme/version` up, zip the content of OUT and install it under Appearance, Themes. `/` is English, `/tr/` Turkish.
The guides at `/docs/` and `/tr/docs/` are written in `docs/guide/{en,tr}/*.md`; `docs.mjs` makes pages of them, and `python3 publish.py OUT`
sends theme and pages (its head says where the key belongs). A new guide needs both languages and a place in `MENU` of `docs.mjs`.
Title, descriptions and sharing pictures are kept by the SEO plugin of the site, the film lies in its media library.

## Where the memory numbers come from

- Gockpit: 256 MB for the whole server, 45 MB of it panel and engine. Own measurement on 31 December 2026: virtual machine, Debian 13
  (arm64), 2 processors, 4 GB, `gockpit setup` and nothing else, median of `MemTotal - MemAvailable` over ten minutes. The same
  machine before the setup: 205 MB.
- CloudPanel (960 MB) and Virtualmin GPL (705 MB), in the note also HestiaCP (1,685 MB): DreamHost, https://www.dreamhost.com/guides/lamp/leaving-cpanel-control-panels-on-a-vps/ , measured on
  20 October 2026 under the same conditions: Debian 13 (arm64), 2 processors, 4 GB, total minus available, median after ten idle minutes. Its empty
  Debian took 210 MB. They start with a database (HestiaCP with mail and filters, too), Gockpit adds these when they are needed.
- cPanel (800-1,500 MB) and Plesk (600-1,200 MB): no measurement with a method is known. The ranges were collected by Panelica, a competitor, https://panelica.com/blog/server-panel-performance-benchmark-2026-panelica-cpanel-plesk-directadmin (March 2026),
  and are always shown as "reported". 2 GB, and 1 GB plus 1 GB of swap, are the makers' minimum (docs.cpanel.net, docs.plesk.com,
  read on 1 January 2027). The figures from adminbolt.com that stood here before were taken off that page on 31 December 2026.
- The same numbers stand in `source/weight.js`, `source/page.html` and `promo/source/film.js`.

## The film

Put it here as `site/film.mp4` and run `node build.mjs`: the section and the button at the top appear, with the size of the file.
Without the file they are not in the page. The poster is `img/film.webp`. Browsers ask for the film only after a click on play.

## Pictures of the panel

`img/{own,cp,pl}-{en,tr}-{light,dark}.webp` (1200x750, kept as 1600x1000) and `-phone.webp` (390x640, kept double) are pictures of the start page from
`go run ./cmd/preview`, signed in as the administrator (own) and as a customer (cp, pl), converted with `cwebp -q 80`.

## On the server

The page carries a strict Content-Security-Policy without inline script or style. Send the same one as a header with
`frame-ancestors 'none'` added, compress text files (brotli or gzip), and let `img/` and `fonts/` be cached.

## Licences

Headlines are set in Gabarito (SIL Open Font License, `fonts/OFL.txt`), reduced to the letters of the two languages. `scenes.js`
contains three.js (MIT, `three.LICENSE.txt`), without the parts this page does not use.
