// npm run stills: draws the still pictures of the scenes, for people without WebGL or without movement, and writes down where
// the words belong. Run it after a change of a scene, and "npm run build" after it.
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { open, webp } from './browser.mjs'

const here = (f) => fileURLToPath(new URL(f, import.meta.url)), port = 8095
const server = spawn(process.execPath, [here('serve.mjs'), port], { stdio: ['ignore', 'pipe', 'inherit'] })
await once(server.stdout, 'data')
//   file, scene, width, height, how far (k), narrow, width of the file
const LIST = [
  ['hero-wide', 'hero', 1440, 800, 0, false, 1600], ['hero-tall', 'hero', 430, 487, 0, true, 860], ['parts', 'parts', 640, 660, 6, false, 1000],
  ['people', 'people', 640, 660, 4, false, 1000], ['memory', 'memory', 1200, 640, 1, false, 1600], ['film', 'hero', 960, 540, 0, true, 1600],
]
const chrome = await open(), places = {}
const draw = async (dark) => {
  const p = await chrome.newPage()
  await p.goto(`http://127.0.0.1:${port}/licences.txt`)
  for (const [file, scene, w, h, k, narrow, width] of LIST) {
    if (file === 'film' && dark) continue
    const [src, at] = await p.evaluate(async (a) => {
      const { picture } = await import('/scene.js'), c = document.createElement('canvas')
      c.width = a.width * 1.5; c.height = Math.round(a.width * 1.5 * a.h / a.w)
      const at = picture(c, a.scene, a.w, a.h, a.dark, a.k, a.narrow)
      return [c.toDataURL('image/png').split(',')[1], at]
    }, { scene, w, h, k, dark, narrow, width })
    const bytes = await webp(p, Buffer.from(src, 'base64'), file === 'film' ? 'film.webp' : `${file}-${dark ? 'dark' : 'light'}.webp`, width, 0.8)
    console.log(file, dark ? 'dark' : 'light', (bytes / 1024).toFixed(0) + ' KB')
    if (at.length) places[scene] = at
  }
}
await Promise.all([draw(false), draw(true)])
places.people[0] = null // in the still picture this word would lie under the one beside it
writeFileSync(here('../src/stills.json'), JSON.stringify(places) + '\n')
await chrome.close()
server.kill()
