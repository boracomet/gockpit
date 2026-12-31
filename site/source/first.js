// Runs before anything is painted: the language and the light that were chosen, or else those of the browser.
const root = document.documentElement, kept = k => { try { return localStorage.getItem('gockpit-' + k) } catch { return null } }
root.lang = kept('lang') || ((navigator.languages || [navigator.language]).find(l => /^(tr|en)\b/i.test(l)) || 'en').slice(0, 2).toLowerCase()
root.dataset.theme = kept('theme') || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')
