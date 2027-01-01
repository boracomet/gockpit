// Runs before anything is painted: the light that was chosen, and the Turkish page for people whose browser asks for it.
const root = document.documentElement, kept = k => { try { return localStorage.getItem('gockpit-' + k) } catch { return null } }
root.dataset.theme = kept('theme') || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')
const other = document.querySelector('link[hreflang=tr]')
if (root.dataset.front == 'en' && other && !location.search && !location.hash && (kept('lang') || (navigator.languages || [navigator.language]).find(l => /^(tr|en)\b/i.test(l)) || 'en').slice(0, 2).toLowerCase() == 'tr') location.replace(other.href)
