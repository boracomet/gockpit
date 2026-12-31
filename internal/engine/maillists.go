package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/lists"
)

// Mailing lists: Postfix starts this program for a letter to a list (internal/lists), as a user that owns nothing but the
// lists. The settings come from the panel; who is on a list is kept beside them, for people join and leave by letter.

const (
	listUser    = brand.Bin + "-lists"
	listHome    = "/var/lib/" + listUser
	listService = brand.Bin + "-list"
	program     = "/usr/local/bin/" + brand.Bin
)

func listOps(e *Engine) {
	add(e, "mail.list_people", func(ctx context.Context, in core.ListChange, _ func(string)) (any, error) {
		if err := in.Check(); err != nil {
			return nil, err
		}
		return listPeople(ctx, in)
	})
}

// listPeople lets the user of the lists do it, so that the files stay theirs.
func listPeople(ctx context.Context, in core.ListChange) (out core.ListPeople, err error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	var b bytes.Buffer
	if err := (cmd{name: "runuser", args: []string{"-u", listUser, "--", program, "list-people"}, in: bytes.NewReader(raw), out: &b, dir: "/"}).run(ctx); err != nil {
		return out, err
	}
	var answer struct {
		core.ListPeople
		Error *core.Error `json:"error"`
	}
	if err := json.Unmarshal(b.Bytes(), &answer); err != nil {
		return out, err
	}
	if answer.Error != nil {
		return out, answer.Error
	}
	return answer.ListPeople, nil
}

// ListHome is where the program finds the lists.
func ListHome() string { return listHome }

func listsBase(ctx context.Context) error {
	if _, err := user.Lookup(listUser); err != nil {
		if err := run(ctx, "useradd", "--system", "--user-group", "--home-dir", listHome, "--shell", "/usr/sbin/nologin", listUser); err != nil {
			return err
		}
	}
	if err := run(ctx, "install", "-d", "-o", "root", "-g", listUser, "-m", "0750", listHome); err != nil {
		return err
	}
	at := listService + "/unix"
	// One letter at a time and few at once: each of them needs some memory for a moment.
	return run(ctx, "postconf", "-M", at+"="+listService+" unix - n n - 2 pipe user="+listUser+" argv="+program+" list-letter ${sender} ${recipient}")
}

func listsSettings() []string {
	return []string{
		"recipient_delimiter = +", listService + "_destination_recipient_limit = 1", "smtpd_authorized_verp_clients = 127.0.0.1",
		// Lists trust what this server noted about a sender. Nobody else may write such a note.
		"header_checks = regexp:" + postfixDir + "/headers",
	}
}

// listLines are the lines that the lists add to the tables of Postfix.
func listLines(m core.MailState, here func(domain string) bool) (boxes, aliases, ways string, all []lists.Settings, err error) {
	for _, d := range m.Domains {
		if len(d.Lists) > core.MostLists {
			return "", "", "", nil, core.ErrNotFound
		}
		if !here(d.Name) {
			continue
		}
		for _, l := range d.Lists {
			if err := l.Check(d.Name); err != nil {
				return "", "", "", nil, err
			}
			for _, a := range core.ListNames(l.Name, d.Name) {
				if a == l.Name+"-owner@"+d.Name {
					aliases += a + " " + strings.Join(l.Owners, ", ") + "\n"
					continue
				}
				boxes += a + " ok\n"
				aliases += a + " " + a + "\n"
				ways += a + " " + listService + ":\n"
			}
			all = append(all, lists.Settings{MailList: l, Domain: d.Name, Lang: d.Lang})
		}
	}
	return boxes, aliases, ways, all, nil
}

func putLists(host string, all []lists.Settings) error {
	if len(all) == 0 {
		return nil
	}
	u, err := user.Lookup(listUser)
	if err != nil {
		return err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	for _, s := range all {
		s.Host = host
		if err := lists.Write(listHome, s, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// ownNotes takes notes about a sender out of letters that bring them along under the name of this server.
func ownNotes(host string) string {
	return "/^Authentication-Results:[[:space:]]*" + strings.ReplaceAll(host, ".", `\.`) + "[[:space:]]*;/ IGNORE\n"
}

// forgetList deletes a list, or all of a domain when name is empty.
func forgetList(domain, name string) error {
	root, err := os.OpenRoot(listHome)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if name == "" {
		return root.RemoveAll(domain)
	}
	return root.RemoveAll(domain + "/" + name)
}

func isList(m core.MailState, address string) bool {
	name, domain, _ := strings.Cut(address, "@")
	return slices.ContainsFunc(m.Domains, func(d core.MailDomain) bool {
		return d.Name == domain && slices.ContainsFunc(d.Lists, func(l core.MailList) bool { return l.Name == name })
	})
}
