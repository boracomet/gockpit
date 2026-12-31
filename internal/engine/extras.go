package engine

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// extras are the rarely used settings of a site in the form the web servers want them.
type extras struct {
	Moves   []move
	Folders []door
	Closed  bool     // only this site shows its pictures
	Through bool     // only visitors who come through Cloudflare
	Media   string   // endings of files other sites like to borrow
	Own     string   // names that may show them
	Down    []string // errors that say that the program is not running and have no page of their own
}

// LiteSpeed writes the rules for LiteSpeed when it stands in front.
func (x extras) LiteSpeed() string {
	var b strings.Builder
	if x.Through {
		// Whoever Cloudflare names a visitor for has the address of Cloudflare in PROXY_REMOTE_ADDR.
		b.WriteString("RewriteCond %{ENV:PROXY_REMOTE_ADDR} ^$\nRewriteCond %{REMOTE_ADDR} !^(127\\.|::1$)\nRewriteCond %{REQUEST_URI} !^/\\.(panel|well-known)/\nRewriteRule .* - [F,L]\n")
	}
	for _, m := range x.Moves {
		if m.Host != "" {
			b.WriteString("RewriteCond %{HTTP_HOST} ^" + m.Host + "(:[0-9]+)?$ [NC]\n")
		}
		b.WriteString("RewriteCond %{THE_REQUEST} \"^\\S+ (?:https?://[^/ ]+)?" + m.Path + m.End + " \"\n")
		to := m.ToRule()
		if m.Part {
			to += "%1"
		}
		if m.Drop && !strings.Contains(to, "?") {
			to += "?" // LiteSpeed does not know QSD
		}
		fmt.Fprintf(&b, "RewriteRule .* %s [R=%d,L,NE]\n", to, m.Code)
	}
	if x.Closed {
		b.WriteString("RewriteCond %{HTTP_REFERER} !^$\nRewriteCond %{HTTP_REFERER} !^https?://(" + x.Own + ")(:[0-9]+)?(/|$) [NC]\nRewriteCond %{REQUEST_URI} \\.(" + x.Media + ")$ [NC]\nRewriteRule .* - [F,L]\n")
	}
	return b.String()
}

// move is a redirect. It looks at the address as the browser sent it, so nothing in it can break out into the answer.
type move struct {
	Host string // regular expression, "" for every name
	Path string // regular expression
	Tail string // what may follow
	End  string // the same for a RewriteRule, which carries the questions behind the ? itself and refuses them in a caught part
	To   string
	Rest bool // the part that Tail caught goes along
	Part bool // the part that End caught goes along
	Drop bool // the questions behind the ? do not go along
	Code int
}

// ToRule is the target inside a RewriteRule, where % and $ mean something.
func (m move) ToRule() string { return noRefs.Replace(m.To) }

type door struct{ Name, Path, Match, File string }

const (
	anything = `(\S*)`
	noAsk    = `(?:\?\S*)?`
	below    = `([^? ]*)` + noAsk
)

const media = "jpe?g|png|gif|webp|avif|svg|ico|mp4|webm|mp3|ogg|pdf|zip"

// kept are addresses that no redirect may take away: certificates are fetched there and error pages live there.
const kept = `(?!\.well-known/acme-challenge/|\.panel/)`

func extrasOf(s *core.Site) extras {
	x := extras{Media: media, Closed: s.Hotlink, Through: s.OnlyCloud}
	if other := s.Other(); s.Main != "" && other != "" {
		main := strings.TrimPrefix(other, "www.")
		if main == other {
			main = "www." + other
		}
		x.Moves = append(x.Moves, move{Host: regexp.QuoteMeta(other), Path: "/" + kept, Tail: anything, End: below, To: "https://" + main + "/", Rest: true, Part: true, Code: 301})
	}
	for _, r := range s.Redirects {
		from, all := strings.CutSuffix(r.From, "*")
		to, rest := strings.CutSuffix(r.To, "*")
		m := move{Code: r.Code, To: strings.ReplaceAll(to, "$", "%24"), Host: nameMatch(r.Name)}
		path, question, asks := strings.Cut(from, "?")
		if u, err := url.Parse(path); err == nil {
			path = u.EscapedPath()
		}
		m.Path = regexp.QuoteMeta(path)
		if path == "/" {
			m.Path = "/" + kept
		}
		switch {
		case all:
			m.Tail, m.End, m.Rest, m.Part, m.Drop = anything, below, rest, rest, !rest
		case asks:
			m.Path += regexp.QuoteMeta("?" + question)
			m.Drop = true
		default:
			// The page itself; a question behind it goes along unless the new address has one.
			m.Tail, m.End, m.Rest = `(\?\S*)?`, noAsk, !strings.Contains(to, "?")
			if path == "/" {
				m.Path = "/"
			}
		}
		x.Moves = append(x.Moves, m)
	}
	for i, f := range s.Folders {
		x.Folders = append(x.Folders, door{fmt.Sprintf("folder%d", i+1), f.Path, regexp.QuoteMeta(f.Path) + "(/|$)", fmt.Sprintf("%s/logins-%d", siteEtc(s.ID), i+1)})
	}
	var own []string
	for _, n := range slices.Concat(s.Names(), s.Friends) {
		own = append(own, nameMatch(n))
	}
	x.Own = strings.Join(own, "|")
	for _, code := range []string{"502", "503", "504"} {
		if s.Pages[code] == "" {
			x.Down = append(x.Down, code)
		}
	}
	return x
}

func nameMatch(n string) string {
	if rest, all := strings.CutPrefix(n, "*."); all {
		return `[^/:]+\.` + regexp.QuoteMeta(rest)
	}
	return regexp.QuoteMeta(n)
}
