// The colours follow the system on the plain pages, too.
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', e => { try { if (localStorage.getItem('gockpit-theme')) return } catch {} document.documentElement.dataset.theme = e.matches ? 'dark' : 'light' })
