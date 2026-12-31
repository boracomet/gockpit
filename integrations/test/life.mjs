// The life of an order with the library for Node.js, against a real panel: HOST= PORT= APP= PIN= PACKAGE= LARGER= node life.mjs
import { createHmac } from 'node:crypto'
import { GockpitError, Shop, genuine } from '../node/gockpit.mjs'

const { HOST: host, PORT: port, APP: password, PIN: pin, PACKAGE, LARGER, N = '7' } = process.env
const shop = new Shop({ host, port: Number(port), password, pin })
const order = 'node-' + N
let bad = 0
const good = async (what, f) => {
  let x = false
  try { x = await f() } catch (e) { console.log(e.message) }
  console.log((x ? 'ok   ' : 'BAD  ') + what)
  if (!x) bad = 1
}
const fails = async (f, field) => { try { await f(); return false } catch (e) { return e instanceof GockpitError && (field === undefined || e.field === field) } }

await good('test', async () => (await shop.choices()).packages.some((p) => p.name === PACKAGE))
await good('another key', () => fails(() => new Shop({ host, port, password, pin: 'sha256//' + 'A'.repeat(43) + '=' }).choices()))
await good('no key', () => fails(() => new Shop({ host, port, password }).choices()))
await good('make', async () => (await shop.make({ order, email: `node${N}@shops.example`, package: PACKAGE, domain: `node${N}.shops.example`, locale: 'tr' })).letter.text.includes('Merhaba') === false)
await good('again', async () => (await shop.make({ order, email: 'x@shops.example', package: PACKAGE })).login === `node${N}@shops.example`)
await good('ready', async () => (await shop.wait(order, 120)).state === 'ready')
const to = await shop.link(order)
await good('link', () => to.startsWith('https://') || to.startsWith('http://'))
console.log('link ' + to)
await good('larger', async () => { await shop.change(order, { package: LARGER }); return (await shop.show(order)).package === LARGER })
await good('more', async () => { const a = (await shop.show(order)).disk_limit; await shop.more(order, { disk: 1024 }); return (await shop.show(order)).disk_limit === a + 1024 })
await good('pause', async () => { await shop.pause(order); return (await shop.all()).find((o) => o.order === order).state === 'paused' })
await good('resume', async () => { await shop.resume(order); return (await shop.wait(order)).state === 'ready' })
await good('refused', async () => await fails(() => shop.make({ order: 'node-x' + N, email: 'y@shops.example', package: 'Yok' }), 'package') && await fails(() => shop.call('list_accounts')))
await good('signature', () => {
  const t = Math.floor(Date.now() / 1000), sign = createHmac('sha256', 's').update(`${t}.{}`).digest('hex')
  return genuine(`t=${t},v1=${sign}`, '{}', 's') && !genuine(`t=${t},v1=${sign}`, '{ }', 's') && !genuine(`t=${t - 900},v1=${sign}`, '{}', 's') && !genuine(undefined, '{}', 's')
})
await good('remove', async () => { await shop.remove(order); await shop.remove(order); return (await shop.show(order)).state === 'gone' })
process.exit(bad)
