package web

import "html/template"

// logoSVG is a squirrel in its small plane. static/favicon.svg is the same animal with fewer lines, for very small sizes.
const logoSVG = `<svg class="logo" viewBox="1 5 64 55" aria-hidden="true"><g transform="rotate(-8 32 34)"><path fill="#d4843c" d="M27 41.5C13 41.5 4 33.5 4 22 4 13 9.5 7 16 7 21 7 24.3 10.5 23.3 14.3 22.5 17.3 19.5 17.2 18.8 20.3 17.9 25 21.5 29 27.5 31.5Z"/><path fill="none" stroke="#eba25f" stroke-width="2.6" stroke-linecap="round" d="M16.8 11.2C11.5 11.6 8.8 16.3 9.1 22 9.5 28.5 13.5 33 19 35"/><g transform="translate(39 29.3) scale(1.1)"><path fill="#d4843c" d="M-9.8-4C-12.2-8-11.8-13.5-9.6-15.6-6.4-14.6-4.3-11.5-4-8ZM9.8-4C12.2-8 11.8-13.5 9.6-15.6 6.4-14.6 4.3-11.5 4-8Z"/><path fill="#eba25f" d="M0-10.5C7-10.5 11.6-5.6 11.6.6 11.6 7 6.5 11 0 11S-11.6 7-11.6.6C-11.6-5.6-7-10.5 0-10.5Z"/><path fill="#f9e0c2" d="M0 2.2C2.4.6 6.6 1.8 6.6 5.6 6.6 9.2 3.6 11 0 11S-6.6 9.2-6.6 5.6C-6.6 1.8-2.4.6 0 2.2Z"/><circle cx="-5.3" cy="-1.2" r="2.1" fill="#272b31"/><circle cx="5.3" cy="-1.2" r="2.1" fill="#272b31"/><path fill="#272b31" d="M-1.7 2.6H1.7Q2.2 2.6 1.9 3.1L.6 4.8Q0 5.4-.6 4.8L-1.9 3.1Q-2.2 2.6-1.7 2.6Z"/><path fill="#fff" d="M-1.5 6.2H1.5V8.7Q1.5 9.3.9 9.3H-.9Q-1.5 9.3-1.5 8.7Z"/><path d="M-10.8-3.5Q0-11.5 10.8-3.5" fill="none" stroke="#272b31" stroke-width="1.9"/><g fill="#cfe1f4" stroke="#272b31" stroke-width="1.3"><rect x="-7.4" y="-9.8" width="6.7" height="5" rx="2.3"/><rect x=".7" y="-9.8" width="6.7" height="5" rx="2.3"/></g></g><path fill="#3a6ea5" d="M3.5 33H9.5Q11 33 11.8 34.3L16 42H8Z"/><path fill="#5b8fd0" d="M5.5 41.5Q5.5 40 7 40H45C54 40 59 43 59 47.5S54 55.5 45 55.5H33C19 55.5 8.5 50.5 5.5 41.5Z"/><path fill="#3a6ea5" d="M53 41.5Q59 43.3 59 47.5T53 53.7Z"/><path fill="#3a6ea5" d="M24.5 46.3H41Q43.5 46.3 42.6 48.6L37.5 59.3Q36.7 61 34.9 61H29Q27 61 26.6 59L22.8 48.6Q22 46.3 24.5 46.3Z"/><path fill="#7d8995" d="M61.2 37.5Q63.3 42 62 47.5T61.2 57.5Q59 53 60.3 47.5T61.2 37.5Z"/><circle cx="60" cy="47.5" r="2.5" fill="#eba25f"/></g></svg>`

// Line icons on a grid of 24, all drawn for this panel.
var icons = map[string]string{
	"activity": "M3 12h4l3-8 4 16 3-8h4",
	"alert":    "M12 4 2.5 20h19ZM12 10v4.5M12 17.3v.01",
	"archive":  "M4 4h16v5H4ZM5.5 9v11h13V9M10 13h4",
	"at":       "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8ZM16 8v5.5c0 3 5 2 5-1.5a9 9 0 1 0-3.5 7",
	"bell":     "M6 16.5V11a6 6 0 0 1 12 0v5.5l1.8 2H4.2ZM10 21h4M12 3v2",
	"bolt":     "M13 3 5 13.5h6L11 21l8-10.5h-6Z",
	"box":      "M12 3l8 4.5v9L12 21l-8-4.5v-9ZM4 7.5l8 4.5 8-4.5M12 12v9",
	"branch":   "M7 4a2 2 0 1 0 0 4 2 2 0 0 0 0-4ZM7 16a2 2 0 1 0 0 4 2 2 0 0 0 0-4ZM17 6a2 2 0 1 0 0 4 2 2 0 0 0 0-4ZM7 8v8M17 10c0 4-10 2-10 6",
	"chart":    "M4 20h16M7 16v-5M12 16V6M17 16v-8",
	"check":    "M5 12.5l4.5 4.5L19 7.5",
	"clock":    "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18ZM12 7v5l3.5 2",
	"code":     "M8 7l-5 5 5 5M16 7l5 5-5 5M13.5 5l-3 14",
	"columns":  "M4 5h16v14H4ZM12 5v14",
	"copy":     "M9 9h11v11H9ZM5 15H4V4h11v1",
	"database": "M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3ZM4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3",
	"dots":     "M5 11.3a.7.7 0 1 0 0 1.4.7.7 0 0 0 0-1.4ZM12 11.3a.7.7 0 1 0 0 1.4.7.7 0 0 0 0-1.4ZM19 11.3a.7.7 0 1 0 0 1.4.7.7 0 0 0 0-1.4Z",
	"down":     "M12 4v11M7 10.5l5 5 5-5M4 20h16",
	"edit":     "M4 20l1-4L16 5l3 3L8 19ZM14 7l3 3",
	"file":     "M6 3h8l4 4v14H6ZM14 3v4h4",
	"film":     "M4 5h16v14H4ZM10 9l5 3-5 3Z",
	"folder":   "M3 6.5A1.5 1.5 0 0 1 4.5 5H9l2 2.5h8.5A1.5 1.5 0 0 1 21 9v8.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5Z",
	"gear":     "M12 8.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7ZM12 3v2.5M12 18.5V21M3 12h2.5M18.5 12H21M5.6 5.6l1.8 1.8M16.6 16.6l1.8 1.8M5.6 18.4l1.8-1.8M16.6 7.4l1.8-1.8",
	"globe":    "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18ZM3 12h18M12 3c3 2.5 4 5.5 4 9s-1 6.5-4 9c-3-2.5-4-5.5-4-9s1-6.5 4-9Z",
	"grid":     "M4 4h6.5v6.5H4ZM13.5 4H20v6.5h-6.5ZM4 13.5h6.5V20H4ZM13.5 13.5H20V20h-6.5Z",
	"heal":     "M12 20.5C6.5 16.5 3.5 13.2 3.5 9.4A4.4 4.4 0 0 1 12 7.6a4.4 4.4 0 0 1 8.5 1.8c0 3.8-3 7.1-8.5 11.1ZM12 10.5v5M9.5 13h5",
	"home":     "M4 11l8-7 8 7M6 9.5V20h12V9.5M10 20v-6h4v6",
	"image":    "M4 5h16v14H4ZM4 16l5-5 4 4 3-3 4 4M15.5 8.5h.01",
	"info":     "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18ZM12 11v5.5M12 7.7v.01",
	"key":      "M8 11a4 4 0 1 0 0 8 4 4 0 0 0 0-8ZM11 12.5 19.5 4M16 7.5l3 3M13.5 10l2 2",
	"laptop":   "M5 5h14v10H5ZM2.5 19h19M5 15l-2.5 4M19 15l2.5 4",
	"link":     "M10 14a4 4 0 0 0 5.7 0l3.1-3.1a4 4 0 0 0-5.7-5.7L12 6.3M14 10a4 4 0 0 0-5.7 0l-3.1 3.1a4 4 0 0 0 5.7 5.7l1.1-1.1",
	"list":     "M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01",
	"lock":     "M5 11h14v9H5ZM8 11V8a4 4 0 0 1 8 0v3M12 14.5v2",
	"mail":     "M3 6h18v12H3ZM3 7l9 6.5L21 7",
	"menu":     "M4 7h16M4 12h16M4 17h16",
	"moon":     "M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5Z",
	"move":     "M4 12h14M12.5 6l6 6-6 6",
	"out":      "M14 4h6v6M20 4l-9 9M18 14v6H4V6h6",
	"pause":    "M8 5v14M16 5v14",
	"people":   "M9 4.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7ZM2.5 20c0-3.6 2.9-5.5 6.5-5.5s6.5 1.9 6.5 5.5M16 5a3.5 3.5 0 0 1 0 6.5M18 14.8c2.2.7 3.5 2.5 3.5 5.2",
	"person":   "M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8ZM4.5 21c0-4 3.3-6 7.5-6s7.5 2 7.5 6",
	"phone":    "M7.5 3h9v18h-9ZM11 18h2",
	"play":     "M7 4.5v15l12-7.5Z",
	"plus":     "M12 5v14M5 12h14",
	"redo":     "M15 6l5 5-5 5M20 11H9.5a5 5 0 0 0 0 10H12",
	"refresh":  "M20 5v5h-5M4 19v-5h5M19.5 10A8 8 0 0 0 5.5 7.5M4.5 14a8 8 0 0 0 14 2.5",
	"right":    "M9 5l7 7-7 7",
	"search":   "M10.5 4a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13ZM15.5 15.5 20 20",
	"server":   "M4 4h16v7H4ZM4 13h16v7H4ZM7.5 7.5h.01M7.5 16.5h.01M11 7.5h6M11 16.5h6",
	"shield":   "M12 3l8 3v6c0 4.5-3.2 7.7-8 9-4.8-1.3-8-4.5-8-9V6ZM8.5 12l2.5 2.5 4.5-5",
	"cart":     "M3 4h3l2.5 11h9L20 8H7M10 19.5h.01M17 19.5h.01",
	"signpost": "M12 3v18M5 5h12l3 3-3 3H5ZM9 21h6",
	"sliders":  "M4 7h9M17 7h3M4 17h3M11 17h9M15 4.5v5M9 14.5v5",
	"sound":    "M4 10v4h3.5L12 17.5v-11L7.5 10ZM15.5 9.5a4 4 0 0 1 0 5M18 7a7.5 7.5 0 0 1 0 10",
	"spark":    "M11 4c.9 5.2 2.8 7.1 8 8-5.2.9-7.1 2.8-8 8-.9-5.2-2.8-7.1-8-8 5.2-.9 7.1-2.8 8-8ZM19 3v4M17 5h4",
	"star":     "M12 3.5l2.6 5.6 6 .7-4.5 4.1 1.2 6L12 17l-5.3 2.9 1.2-6L3.4 9.8l6-.7Z",
	"terminal": "M4 5h16v14H4ZM7.5 9.5l3 2.5-3 2.5M12.5 15h4",
	"text":     "M5 6h14M5 10h14M5 14h9M5 18h6",
	"trash":    "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5",
	"rise":     "M12 19V5M6 11l6-6 6 6",
	"undo":     "M9 6l-5 5 5 5M4 11h10.5a5 5 0 0 1 0 10H12",
	"up":       "M12 16V5M7 9.5l5-5 5 5M4 20h16",
	"upload":   "M12 16V5M7 9.5l5-5 5 5M4 16v4h16v-4",
	"x":        "M6 6l12 12M18 6 6 18",
}

func icon(name string) template.HTML {
	d, ok := icons[name]
	if !ok {
		d = icons["info"]
	}
	return template.HTML(`<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="` + d + `"/></svg>`)
}
