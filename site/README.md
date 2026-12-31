# The page of Gockpit

One page in English and Turkish, light and dark. `index.html` and the files beside it are finished: any server for static
files can show them. The page loads nothing from other addresses, sets no cookies and counts nobody.

    npm ci
    npm run serve      # http://127.0.0.1:8093, only for this computer
    npm run build      # after a change in src/: makes page.js and scene.js and prints the sizes

To put it online, upload everything except `src/`, `tools/`, `preview/`, `node_modules/`, `package*.json` and this file.
`preview/` holds pictures of the page for whoever reads the repository.

## Where things are

- `index.html`: all texts, both languages side by side as `<span lang="en">` and `<span lang="tr">`. `style.css`: the look.
- `first.js`: language and theme before the first paint. `src/page.js`: switches, film, still pictures.
- `src/hero.js`, `parts.js`, `people.js`, `memory.js`: the four scenes. `src/kit.js`: the squirrel, colours and shapes.
  `src/scene.js`: draws the scenes that are in sight, and nothing when none is.

After a change of a scene draw the still pictures again, for people without WebGL or without movement:

    npm run build && npm run stills && npm run build

## Film

Put `film.mp4` beside `index.html` and run `npm run build`: its place appears. Without the file it stays hidden. The film is
loaded when somebody presses play. The picture before that is `img/film.webp`.

## Pictures of the panel

Start `go run ./cmd/preview` in the repository, then `npm run pictures` here. This and `npm run stills` need Google Chrome.

## Before it goes online

- Compare the lists of what is ready and missing, and their date, with `docs/features.md`.
- Read the two sources beside the memory picture again. The numbers were read on 31 December 2026.
- Send `Content-Security-Policy: frame-ancestors 'none'` as a header, a page cannot say that itself. Compress the text files.
- There is no picture for shared links yet, because it needs the address of the page.

## Measured on 31 December 2026

Google Chrome without a window on a Mac, a phone of 390 x 844 points only imitated. No real phone was used.

| | |
| --- | --- |
| First view on a phone, not compressed | 115 KB |
| Scenes, loaded after it | 585 KB, 151 KB with gzip |
| Pictures a second while scrolling | 60, with a processor 4 times slower 59, 6 times slower 58 |
| Longest stop with a processor 4 times slower | 0.28 s, when the first scene starts |
| Lowest contrast of text, words in the scenes included | 4.8 : 1 |

## Licences

`licences.txt` holds those of three.js (MIT) and of the font Gabarito (OFL). `font/` has only the letters both languages need,
cut with `pyftsubset` from `@fontsource-variable/gabarito`.
