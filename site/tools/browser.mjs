// What the two picture tools share: Google Chrome without a window, and pictures as WebP, made by the browser itself.
import { chromium } from 'playwright-core'
import { writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

export const IMG = fileURLToPath(new URL('../img/', import.meta.url))
export const open = () => chromium.launch({ channel: 'chrome', args: ['--use-angle=' + (process.platform === 'darwin' ? 'metal' : 'default'), '--ignore-gpu-blocklist', '--force-color-profile=srgb'] })

// webp shrinks a PNG to the given width and saves it.
export async function webp(page, png, file, width, quality = 0.82) {
  const data = await page.evaluate(async ([src, width, quality]) => {
    const i = new Image(); i.src = src; await i.decode()
    const c = document.createElement('canvas'); c.width = width; c.height = Math.round(i.height * width / i.width)
    const x = c.getContext('2d'); x.imageSmoothingQuality = 'high'; x.drawImage(i, 0, 0, c.width, c.height)
    return c.toDataURL('image/webp', quality)
  }, ['data:image/png;base64,' + png.toString('base64'), width, quality])
  const out = Buffer.from(data.split(',')[1], 'base64')
  writeFileSync(IMG + file, out)
  return out.length
}
