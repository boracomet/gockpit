package engine

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// What happens to the mail of a mailbox when it comes in is one Sieve script. It lies outside of the mailbox and belongs
// to root, so a broken or hostile mailbox changes nothing about it.

const sieveDir = "/etc/dovecot/panel"

func sieveText(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\x00", "").Replace(s) + `"`
}

func sieveList(all []string) string {
	out := make([]string, len(all))
	for i, s := range all {
		out[i] = sieveText(s)
	}
	return "[" + strings.Join(out, ", ") + "]"
}

// sieveScript puts it together. also are all addresses under which people write to this mailbox.
func sieveScript(b core.Mailbox, also []string) (string, error) {
	if err := b.Rules.Check(); err != nil {
		return "", err
	}
	var s strings.Builder
	if b.Reply != "" {
		if len(b.Reply) > 8000 {
			return "", core.Bad("reply", core.T("This text is too long.", "Bu metin çok uzun."))
		}
		subject, err := core.Line("subject", b.Subject, 200)
		if err != nil {
			return "", err
		}
		if subject == "" {
			subject = "Re"
		}
		// Mail that is itself automatic gets no answer, Sieve sees to that.
		answer := "vacation :days 1 :addresses " + sieveList(also) + " :subject " + sieveText(subject) + " " + sieveText(b.Reply) + ";"
		var when []string
		if b.Rules.From != "" {
			when = append(when, `currentdate :value "ge" "date" `+sieveText(b.Rules.From))
		}
		if b.Rules.Until != "" {
			when = append(when, `currentdate :value "le" "date" `+sieveText(b.Rules.Until))
		}
		if len(when) > 0 {
			answer = "if allof(" + strings.Join(append(when, "true"), ", ") + ") { " + answer + " }"
		}
		s.WriteString(answer + "\n")
	}
	if s.Len() == 0 {
		return "", nil
	}
	return "# Written by the panel. Changes in this file are lost.\nrequire [\"vacation\", \"date\", \"relational\"];\n" + s.String(), nil
}

// sieves writes the scripts of all mailboxes and removes those nobody needs any more.
func sieves(ctx context.Context, m core.MailState) error {
	also := map[string][]string{}
	for _, al := range m.Aliases {
		for _, to := range al.To {
			if !strings.HasPrefix(al.From, "@") {
				also[to] = append(also[to], al.From)
			}
		}
	}
	keep, fresh := map[string]bool{}, []string{}
	group := groupOf("vmail")
	folder := func(path string) error {
		if err := os.MkdirAll(path, 0o750); err != nil {
			return err
		}
		return errors.Join(os.Chmod(path, 0o750), ownedBy(path, 0, group))
	}
	if err := folder(sieveDir); err != nil {
		return err
	}
	for _, b := range m.Boxes {
		local, domain, _ := strings.Cut(b.Address, "@")
		if core.MailLocal(local) != nil {
			return core.ErrNotFound
		}
		text, err := sieveScript(b, append([]string{b.Address}, slices.Sorted(slices.Values(also[b.Address]))...))
		if err != nil {
			return err
		}
		if text == "" {
			continue
		}
		dir := sieveDir + "/" + domain
		if !keep[dir] {
			if err := folder(dir); err != nil {
				return err
			}
		}
		path := dir + "/" + local + ".sieve"
		keep[dir], keep[path], keep[dir+"/"+local+".svbin"] = true, true, true
		changed, err := write(path, text, 0o640)
		if err != nil {
			return err
		}
		if err := ownedBy(path, 0, group); err != nil {
			return err
		}
		if changed || !exists(dir+"/"+local+".svbin") {
			fresh = append(fresh, strings.TrimSuffix(path, ".sieve"))
		}
	}
	for _, f := range fresh {
		if err := run(ctx, "sievec", f+".sieve", f+".svbin"); err != nil {
			slog.Error("mail rules not understood", "file", f, "err", err)
			if err := drop(f+".sieve", f+".svbin"); err != nil {
				return err
			}
			continue
		}
		if err := errors.Join(os.Chmod(f+".svbin", 0o640), ownedBy(f+".svbin", 0, group)); err != nil {
			return err
		}
	}
	dirs, err := os.ReadDir(sieveDir)
	if err != nil {
		return err
	}
	for _, d := range dirs {
		dir := filepath.Join(sieveDir, d.Name())
		if !keep[dir] {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, f := range files {
			if path := filepath.Join(dir, f.Name()); !keep[path] {
				if err := os.RemoveAll(path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
