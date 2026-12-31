// Gockpit for Node.js 20 or newer: sells hosting from a program of your own. No dependencies.
//
//   import { Shop } from './gockpit.mjs'
//   const shop = new Shop({ host: 'panel.example.com', password: process.env.GOCKPIT })
//   const made = await shop.make({ order: 'A-1001', email: 'ada@example.com', package: 'Starter', domain: 'example.com' })
//   res.redirect(await shop.link('A-1001'))   // one click, without a password

import { createHash, createHmac, timingSafeEqual, X509Certificate } from 'node:crypto'
import { request } from 'node:https'

/** Something the panel said no to. field names the value that is not right, status is the one of HTTP or 0. */
export class GockpitError extends Error {
  constructor(message, { field = '', status = 0 } = {}) {
    super(message)
    this.name = 'GockpitError'
    this.field = field
    this.status = status
  }
}

const filled = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== null && v !== '' && v !== false))

export class Shop {
  #host; #port; #password; #pin

  /** pin is the fingerprint of the panel's key, sha256//…, only for a panel whose certificate nobody signed. */
  constructor({ host, port = 8443, password, pin = '' }) {
    if (!host || !password) throw new GockpitError('The address of the panel and an app password are needed.')
    if (pin && !/^sha256\/\/[A-Za-z0-9+/]{43}=$/.test(pin)) throw new GockpitError('The fingerprint of the panel has to look like sha256//….')
    this.#host = host; this.#port = port; this.#password = password; this.#pin = pin
  }

  /** Packages, programs, servers and languages an order can choose from. Good for testing the connection, too. */
  choices() { return this.call('order_choices') }
  /** Sets up an order. The same number again answers with the same account and makes nothing twice. */
  async make(order) { return (await this.call('make_order', filled(order))).data }
  /** How an order stands, and everything its customer has to know. */
  show(order) { return this.call('show_order', { order }) }
  /** All orders with their disk space and traffic in MB. */
  all() { return this.call('list_orders') }
  /** Waits until the website of an order is ready. */
  async wait(order, seconds = 300) {
    for (const end = Date.now() + seconds * 1000; ; await new Promise((go) => setTimeout(go, 3000))) {
      const o = await this.show(order)
      if (o.state !== 'working' || Date.now() >= end) return o
    }
  }
  /** Changes package, password, email or name. */
  async change(order, fields) { await this.call('change_order', { ...filled(fields), order }) }
  /** Extras on top of the package, such as { disk: 5120, domains: 2 }. 0 takes one back. */
  async more(order, extras) { await this.call('give_order_more', { ...extras, order }) }
  async pause(order) { await this.call('pause_order', { order, on: true }) }
  async resume(order) { await this.call('pause_order', { order, on: false }) }
  /** Deletes the account of an order. Its backups stay in the panel. */
  async remove(order) { await this.call('remove_order', { order, confirm: order }) }
  /** An address that signs in once, within two minutes. Make it when somebody clicks. open: panel, sites, files, databases, mail, dns, backups, apps, usage, or app for the installed program. */
  async link(order, open = 'panel') { return (await this.call('order_link', { order, open })).data.link }

  /** Any tool of the panel by its name. GET /api on the panel lists them. */
  call(name, fields = {}) {
    const body = Buffer.from(JSON.stringify(fields))
    return new Promise((good, bad) => {
      const r = request({
        host: this.#host, port: this.#port, path: '/api/' + encodeURIComponent(name), method: 'POST', timeout: 90_000, agent: false,
        headers: { 'content-type': 'application/json', accept: 'application/json', authorization: 'Bearer ' + this.#password, 'content-length': body.length },
        rejectUnauthorized: !this.#pin, // then the key itself is checked below, before anything is sent
      }, (res) => {
        const parts = []
        res.on('data', (d) => parts.push(d)).on('error', bad).on('end', () => {
          let out = null
          try { out = JSON.parse(Buffer.concat(parts).toString()) } catch { /* not from the panel */ }
          if (res.statusCode !== 200 || out === null) return bad(new GockpitError(out?.error?.text ?? `The panel answered with status ${res.statusCode}.`, { field: out?.error?.field, status: res.statusCode }))
          if (out.work?.error) return bad(new GockpitError(out.work.error))
          good(out)
        })
      })
      r.on('timeout', () => r.destroy(new Error('it took too long')))
      r.on('error', (e) => bad(e instanceof GockpitError ? e : new GockpitError('The panel does not answer: ' + e.message)))
      if (!this.#pin) return r.end(body)
      r.on('socket', (s) => s.once('secureConnect', () => {
        const key = new X509Certificate(s.getPeerCertificate().raw).publicKey.export({ type: 'spki', format: 'der' })
        if ('sha256//' + createHash('sha256').update(key).digest('base64') !== this.#pin) return r.destroy(new GockpitError('This is not the panel: its key has another fingerprint.'))
        r.end(body)
      }))
    })
  }
}

/** Tells whether a message really comes from the panel: header is X-Gockpit-Signature, body the raw text, secret what "Notifications" showed. */
export function genuine(header, body, secret, age = 300) {
  const m = /^t=(\d{1,12}),v1=([0-9a-f]{64})$/.exec(header ?? '')
  if (!m || Math.abs(Date.now() / 1000 - Number(m[1])) > age) return false
  return timingSafeEqual(createHmac('sha256', secret).update(m[1] + '.').update(body).digest(), Buffer.from(m[2], 'hex'))
}
