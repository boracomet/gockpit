package builder

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// A form needs something that takes the words in, so a website with one gets a small PHP program beside its pages. It puts
// each message into a file of its own in a hidden folder beside the public one, and sends it by e-mail when somebody wants.

const (
	Sender   = "send.php"
	Messages = ".messages" // the folder, beside the public one
)

var reMessage = regexp.MustCompile(`^[0-9]{10}-[0-9a-f]{16}\.json$`)

// IsMessage tells whether a file in that folder is a message.
func IsMessage(name string) bool { return reMessage.MatchString(name) }

// Message is what a visitor wrote. All of it comes from a stranger.
type Message struct {
	ID     string   `json:"id"`
	At     int64    `json:"at"`
	Page   string   `json:"page"`
	Name   string   `json:"name"`
	Email  string   `json:"email"`
	Text   string   `json:"text"`
	More   []Answer `json:"more,omitempty"`
	Mailed bool     `json:"mailed"`
}

type Answer struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// ReadMessage takes in such a file. The folder belongs to the customer, so there may be anything in it.
func ReadMessage(name, text string) (m Message, ok bool) {
	if !IsMessage(name) || json.Unmarshal([]byte(text), &m) != nil || m.Name == "" {
		return m, false
	}
	m.ID = strings.TrimSuffix(name, ".json")
	return m, true
}

var reMail = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$`)

// HasForm tells whether a visitor can write something anywhere.
func (s *Site) HasForm() bool {
	for _, p := range s.Pages {
		for _, t := range p.Parts {
			if t.Kind == "form" {
				return true
			}
		}
	}
	return false
}

// formID names a form for the program: the page and the place on it.
func formID(p Page, n int) string {
	return fmt.Sprintf("%s-%d", strings.TrimSuffix(p.File(), ".html"), n+1)
}

// formWords are what stands around the fields, in the language of the website.
func (s *Site) formWords() map[string]string {
	lang, _, _ := strings.Cut(s.Lang, "-")
	say := func(en, tr string) string { return core.T(en, tr).In(lang) }
	return map[string]string{
		"name": say("Your name", "Adınız"), "email": say("Your e-mail address", "E-posta adresiniz"), "message": say("Your message", "Mesajınız"), "send": say("Send", "Gönder"),
		"sent":  say("Thank you. Your message has arrived.", "Teşekkürler. Mesajınız ulaştı."),
		"wrong": say("This did not work. Please fill in your name, e-mail address and message.", "Olmadı. Lütfen adınızı, e-posta adresinizi ve mesajınızı yazın."),
		"later": say("There are too many messages right now. Please try again in an hour.", "Şu anda çok fazla mesaj var. Lütfen bir saat sonra yeniden deneyin."),
		"empty": say("Leave this empty", "Burayı boş bırakın"),
	}
}

// php writes a text so that PHP reads exactly this text and nothing else.
func php(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// PHP is the program behind the forms. domain is the name the letters come from, and public the folder visitors see.
func (s *Site) PHP(domain, public string) string {
	var b strings.Builder
	b.WriteString(phpMark)
	up := 0
	for _, x := range strings.Split(public, "/") {
		if x != "" && x != "." {
			up++
		}
	}
	fmt.Fprintf(&b, "$box = __DIR__ . %s;\n$site = %s;\n$sender = %s;\n$forms = array(\n", php(strings.Repeat("/..", up)+"/"+Messages), php(s.Name), php("noreply@"+strings.TrimPrefix(domain, "*.")))
	lang, _, _ := strings.Cut(s.Lang, "-")
	for _, p := range s.Pages {
		for i, t := range p.Parts {
			if t.Kind != "form" {
				continue
			}
			var asks []string
			for _, x := range t.Items {
				asks = append(asks, php(x.Title))
			}
			fmt.Fprintf(&b, "\t%s => array('n' => %d, 'back' => %s, 'page' => %s, 'to' => %s, 'subject' => %s, 'asks' => array(%s)),\n",
				php(formID(p, i)), i+1, php(p.File()), php(p.Title), php(t.To), php(core.Tf("Message from %s", "%s sitesinden mesaj", s.Name).In(lang)), strings.Join(asks, ", "))
		}
	}
	b.WriteString(");\n")
	raw, _ := assets.ReadFile("send.php")
	b.Write(raw)
	return b.String()
}

const phpMark = "<?php\n/* Made with " + brand.Name + ". The next time the pages go online, this file is written anew. */\n"
