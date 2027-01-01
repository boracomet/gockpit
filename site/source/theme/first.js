// Runs before anything is painted: the light that was chosen, and the Turkish page for those it is for.
const root = document.documentElement, kept = k => { try { return localStorage.getItem('gockpit-' + k) } catch { return null } }
root.dataset.theme = kept('theme') || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')
// Everybody is greeted in English, whoever asks for Turkish or comes from Turkey in Turkish, and what somebody chose stays.
const other = document.querySelector('link[hreflang=tr]')
if (root.dataset.front == 'en' && other && !location.search && !location.hash) {
  const mine = kept('lang'), go = () => location.replace(other.href)
  if (mine == 'tr' || !mine && /^tr\b/i.test(navigator.language || '')) go()
  // Cloudflare stands before the site and says at this address of it which country a visitor comes from.
  else if (!mine) fetch('/cdn-cgi/trace', { signal: AbortSignal.timeout(1500) }).then(r => r.ok ? r.text() : '').then(t => { if (/^loc=TR$/m.test(t) && !kept('lang') && !location.hash) go() }).catch(() => {})
}
