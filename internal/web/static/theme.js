// Runs before the page is drawn, so that it never flashes in the wrong colours.
document.documentElement.classList.add("js")
try { const t = localStorage.getItem("theme"); if (t) document.documentElement.dataset.theme = t } catch {}
