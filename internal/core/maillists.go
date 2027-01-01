package core

import (
	"slices"
	"strings"
)

// MailList is an address whose letters go to many. Who gets them is kept on the server, for people join and leave by letter.
type MailList struct {
	Name    string   `json:"name"`              // the part before the @
	Title   string   `json:"title"`             // what people see
	Talk    bool     `json:"talk,omitempty"`    // everybody on it may write; else only the ones below
	Writers []string `json:"writers,omitempty"` // may write to it besides the owners
	Owners  []string `json:"owners"`            // look after it and get letters to NAME-owner@
	Closed  bool     `json:"closed,omitempty"`  // nobody can join by letter
	Tag     bool     `json:"tag,omitempty"`     // subjects begin with [Title]
}

const (
	MostLists   = 50   // in one domain
	MostMembers = 2000 // of one list
)

// ListWords are the further addresses of a list: NAME-join@ and so on.
var ListWords = []string{"join", "leave", "confirm", "bounce", "owner"}

// ListNames are all addresses of a list, itself first.
func ListNames(name, domain string) []string {
	out := []string{name + "@" + domain}
	for _, w := range ListWords {
		out = append(out, name+"-"+w+"@"+domain)
	}
	return out
}

func addresses(field string, all []string, most int) (out []string, err error) {
	for _, a := range all {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if a, err = Email(field, a); err != nil {
			return nil, err
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if len(out) > most {
		return nil, Bad(field, Tf("%d addresses are the most.", "En çok %d adres olabilir.", most))
	}
	return out, nil
}

// Check looks at everything a person may have typed.
func (l *MailList) Check(domain string) (err error) {
	l.Name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(l.Name)), "@"+domain)
	if err := MailLocal(l.Name); err != nil {
		return err
	}
	if len(l.Name) > 50 || strings.Contains(l.Name, "+") {
		return Bad("name", T("Take a shorter name with letters and numbers.", "Harf ve rakamlardan daha kısa bir ad seçin."))
	}
	for _, w := range ListWords {
		if strings.HasSuffix(l.Name, "-"+w) {
			return Bad("name", Tf("A name cannot end with -%s, lists use this themselves.", "Ad -%s ile bitemez, bunu listelerin kendisi kullanır.", w))
		}
	}
	if l.Title = Clip(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>"[]\`, r) {
			return ' '
		}
		return r
	}, l.Title), 80); l.Title == "" {
		l.Title = l.Name
	}
	if l.Owners, err = addresses("owners", l.Owners, 20); err != nil {
		return err
	}
	if len(l.Owners) == 0 {
		return Bad("owners", T("Write the address of somebody who looks after the list.", "Listeyle ilgilenen birinin adresini yazın."))
	}
	for _, o := range l.Owners {
		if slices.Contains(ListNames(l.Name, domain), o) {
			return Bad("owners", T("The list cannot look after itself.", "Liste kendi kendisiyle ilgilenemez."))
		}
	}
	l.Writers, err = addresses("writers", l.Writers, 200)
	return err
}

// ListMember is somebody on a list.
type ListMember struct {
	Address string `json:"address"`
	Since   int64  `json:"since"`
	Bad     int    `json:"bad,omitempty"`      // on so many days letters came back
	LastBad int64  `json:"last_bad,omitempty"` // when that was
	Paused  bool   `json:"paused,omitempty"`   // gets nothing until somebody lets it again
}

// ListChange is what the panel wants to change about the people on a list. Without anything it only looks.
type ListChange struct {
	Address string   `json:"address"`
	Add     []string `json:"add,omitempty"` // one that is there already and paused gets letters again
	Remove  []string `json:"remove,omitempty"`
}

// ListPeople is the answer.
type ListPeople struct {
	Members []ListMember `json:"members"`
	Waiting int          `json:"waiting"` // letters that nobody has answered yet: to join, to leave, to write
	Added   int          `json:"added,omitempty"`
	Removed int          `json:"removed,omitempty"`
	Changed int64        `json:"changed,omitempty"` // when somebody came or left the last time
}

func (c *ListChange) Check() (err error) {
	if c.Address, err = Email("address", c.Address); err != nil {
		return err
	}
	if c.Add, err = addresses("add", c.Add, MostMembers); err != nil {
		return err
	}
	c.Remove, err = addresses("remove", c.Remove, MostMembers)
	return err
}
