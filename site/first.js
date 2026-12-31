// Runs before anything is drawn: which language and which theme. Nothing else belongs in here.
(function () {
  var root = document.documentElement, get = function (k) { try { return localStorage.getItem('gockpit-' + k) } catch (e) { return null } }
  var asked = new URLSearchParams(location.search).get('lang') || get('lang'), theme = get('theme')
  var likes = (navigator.languages || [navigator.language || 'en']).map(function (l) { return l.slice(0, 2).toLowerCase() })
  root.lang = asked === 'tr' || asked === 'en' ? asked : likes.filter(function (l) { return l === 'tr' || l === 'en' })[0] || 'en'
  if (theme === 'light' || theme === 'dark') root.setAttribute('data-theme', theme)
  root.classList.add('js')
})()
