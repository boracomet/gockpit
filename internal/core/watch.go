package core

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Look asks an engine for one page of a site. The engine only ever asks the web server on its own machine for it.
type Look struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
	Word string `json:"word,omitempty"` // has to stand on the page
}

// Seen is what came back.
type Seen struct {
	ID      int64  `json:"id"`
	Why     string `json:"why,omitempty"` // "" when an answer came, otherwise refused, late, broken or gone
	Code    int    `json:"code,omitempty"`
	MS      int    `json:"ms"`
	Word    bool   `json:"word,omitempty"`    // the word was there
	Until   int64  `json:"until,omitempty"`   // when the certificate ends, 0 when it only vouches for itself
	Trusted bool   `json:"trusted,omitempty"` // a browser would take the certificate
}

// WatchPath checks which page of a site is asked for. It is a path and never a whole address.
func WatchPath(field, s string) (string, error) {
	s, err := Line(field, s, 500)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "/", nil
	}
	u, err := url.ParseRequestURI(s)
	if err != nil || !strings.HasPrefix(s, "/") || u.Host != "" || u.Scheme != "" || strings.ContainsAny(s, " \\#") {
		return "", Bad(field, T("Write a page of this site that starts with /, such as /shop.", "Bu sitenin / ile başlayan bir sayfasını yazın, örneğin /magaza."))
	}
	return s, nil
}

// How a finding of the doctor stands.
const (
	Fine = "ok"
	Warn = "warn" // works, but not for long or not well
	Sick = "bad"
)

// LostSite begins the ID of a finding about a site the server does not know. The number of the site follows.
const LostSite = "lost:"

// Advice begins the ID of a finding that is no fault: it could be harder to break in. Somebody may put it aside.
const Advice = "advice:"

// Finding is one thing the doctor looked at.
type Finding struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Title  Text   `json:"title"`
	Why    Text   `json:"why"`              // why it matters
	Detail string `json:"detail,omitempty"` // what the program itself said
	Fix    *Text  `json:"fix,omitempty"`    // what a repair does, told before it does it. Without one there is no safe repair
	Alone  bool   `json:"alone,omitempty"`  // is not repaired together with the others, only when somebody asks for it
	Link   string `json:"link,omitempty"`   // a page that helps
	Site   int64  `json:"site,omitempty"`
	Aside  bool   `json:"aside,omitempty"` // somebody knows and wants it this way
}

// phpEnds says when the makers of PHP stop closing holes in a version. Versions before these get nothing any more.
var phpEnds = map[string]string{"8.2": "2026-12-31", "8.3": "2027-12-31", "8.4": "2028-12-31", "8.5": "2029-12-31"}

// PHPOld tells whether a version of PHP gets no security updates from its makers on that day.
func PHPOld(version string, on time.Time) bool {
	if end, ok := phpEnds[version]; ok {
		return on.UTC().Format(time.DateOnly) >= end
	}
	var major, minor int
	if n, _ := fmt.Sscanf(version, "%d.%d", &major, &minor); n != 2 {
		return false
	}
	return major < 8 || major == 8 && minor < 2 // one that is not in the list yet is newer than this panel
}
