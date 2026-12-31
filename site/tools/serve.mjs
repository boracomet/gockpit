// npm run serve [PORT]: a plain static server for this folder, only for this computer.
import { createServer } from 'node:http'
import { createReadStream, statSync } from 'node:fs'
import { extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url)), port = +(process.argv[2] || process.env.PORT || 8093)
const TYPES = {
  '.html': 'text/html; charset=utf-8', '.css': 'text/css', '.js': 'text/javascript', '.svg': 'image/svg+xml', '.webp': 'image/webp',
  '.woff2': 'font/woff2', '.txt': 'text/plain; charset=utf-8', '.mp4': 'video/mp4',
}
createServer((q, a) => {
  let file = join(root, normalize('/' + decodeURIComponent(new URL(q.url, 'http://x').pathname)))
  if (file.endsWith('/')) file += 'index.html'
  try {
    const { size } = statSync(file), range = /^bytes=(\d+)-(\d*)$/.exec(q.headers.range || '')
    const from = range ? +range[1] : 0, to = range?.[2] ? +range[2] : size - 1
    const head = { 'content-type': TYPES[extname(file)] || 'application/octet-stream', 'content-length': to - from + 1, 'accept-ranges': 'bytes', 'cache-control': 'no-store' }
    if (range) head['content-range'] = `bytes ${from}-${to}/${size}`
    a.writeHead(range ? 206 : 200, head)
    createReadStream(file, { start: from, end: to }).pipe(a)
  } catch { a.writeHead(404).end('not here') }
}).listen(port, '127.0.0.1', () => console.log(`http://127.0.0.1:${port}`))
