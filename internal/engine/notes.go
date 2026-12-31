package engine

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/lists"
	"github.com/boracomet/gockpit/internal/notes"
)

// What belongs to mail beside the letters travels in /meta of a backup:
//
//	boxes/ADDRESS/  calendars and contacts, and what mail in the browser keeps
//	lists/          who is on a mailing list
//	doors/          the certificates of the names of a mail domain
//
// The files about mailboxes belong to the user of the door, so a program that runs as this user reads and writes them.

// NotesHome is where that program finds them.
func NotesHome() notes.Home { return notes.Home{Dav: davHome, Cube: cubeDB, Temp: doorHome + "/temp"} }

func notesTool(ctx context.Context, in io.Reader, out io.Writer, args ...string) error {
	return cmd{name: "runuser", args: append([]string{"-u", doorUser, "--", program, "mailbox-notes"}, args...), in: in, out: out, dir: "/"}.run(ctx)
}

func hasNotes() bool {
	_, err := user.Lookup(doorUser)
	return err == nil && exists(doorHome)
}

// packNotes writes it into the folder of a backup. What cannot be read is said and left out: the letters matter more.
func packNotes(ctx context.Context, dir string, p *core.Parcel, log func(string)) error {
	for _, d := range []string{"/boxes", "/lists", "/doors"} {
		if err := os.Mkdir(dir+d, 0o700); err != nil {
			return err
		}
	}
	var boxes []string
	st, err := mailState()
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	for _, m := range p.Mail {
		for _, b := range m.Boxes {
			boxes = append(boxes, b.Address)
		}
		if m.Settings == nil {
			continue
		}
		for _, l := range m.Settings.Lists {
			raw, err := listFile(m.Domain, l.Name)
			if err != nil {
				log("! " + l.Name + "@" + m.Domain + ": " + err.Error())
				continue
			}
			if raw != nil {
				if err := os.WriteFile(dir+"/lists/"+l.Name+"@"+m.Domain+".json", raw, 0o600); err != nil {
					return err
				}
			}
		}
		if i := slices.IndexFunc(st.Domains, func(d core.MailDomain) bool { return d.Name == m.Domain && d.ID > 0 }); i >= 0 {
			id := -st.Domains[i].ID
			if c := certInfo(id); c != nil && !c.Self {
				if err := errors.Join(copyPlain(certDir(id)+"/key.pem", dir+"/doors/"+m.Domain+".key"), copyPlain(certDir(id)+"/full.pem", dir+"/doors/"+m.Domain+".pem")); err != nil {
					return err
				}
			}
		}
	}
	if len(boxes) == 0 || !hasNotes() {
		return nil
	}
	ask, err := json.Marshal(boxes)
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { pw.CloseWithError(notesTool(ctx, bytes.NewReader(ask), pw, "save")) }()
	bad, err := notes.Each(pr, func(address, name string, size int64, r io.Reader) error {
		if !slices.Contains(boxes, address) {
			return core.ErrDenied
		}
		if err := os.MkdirAll(dir+"/boxes/"+address, 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(dir+"/boxes/"+address+"/"+name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.CopyN(f, r, size)
		return errors.Join(err, f.Close())
	})
	if err == nil {
		_, err = io.Copy(io.Discard, pr) // the end of the program counts too
	}
	for _, a := range sortedKeys(bad) {
		log("! " + a + ": " + bad[a])
	}
	return err
}

// listFile reads who is on a list. The folder belongs to the user of the lists, so it may hold anything.
func listFile(domain, name string) ([]byte, error) {
	root, err := os.OpenRoot(listHome)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, st, err := (&box{Root: root}).open(domain + "/" + name + "/" + lists.MembersFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.Size() > mostPeople {
		return nil, core.ErrDenied
	}
	return io.ReadAll(io.LimitReader(f, mostPeople))
}

const mostPeople = 4 << 20

type notesArgs struct {
	Source
	Boxes []string // addresses of mailboxes
	Lists []string // and of lists
}

// restoreNotes puts it back. An older backup does not have it; then everything stays as it is.
func (e *Engine) restoreNotes(ctx context.Context, in notesArgs, log func(string)) error {
	if err := in.check(); err != nil {
		return err
	}
	only := []string{}
	for _, a := range append(slices.Clone(in.Boxes), in.Lists...) {
		if _, err := mailFolder(a); err != nil {
			return err
		}
	}
	for _, a := range in.Boxes {
		only = append(only, "boxes/"+a)
	}
	for _, a := range in.Lists {
		only = append(only, "lists/"+a+".json")
	}
	if len(only) == 0 {
		return nil
	}
	if len(only) > 200 { // a command line has an end
		only = []string{"boxes", "lists"}
	}
	dir, done, err := in.meta(ctx, only...)
	if err != nil {
		return err
	}
	defer done()
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // an import without it
	}
	if err != nil {
		return err
	}
	defer root.Close()
	bad := map[string]string{}
	if err := e.loadPeople(ctx, root, in.Lists, bad); err != nil {
		return err
	}
	if err := loadNotes(ctx, root, in.Boxes, bad); err != nil {
		return err
	}
	for _, a := range sortedKeys(bad) {
		log("! " + a + ": " + bad[a])
	}
	if len(bad) > 0 {
		return &core.Error{Status: 500, Code: "notes", Msg: core.Tf("The lists, calendars, contacts or webmail settings of these addresses could not be brought back: %s", "Şu adreslerin listeleri, takvimleri, kişileri ya da web posta ayarları geri getirilemedi: %s", strings.Join(sortedKeys(bad), ", "))}
	}
	return nil
}

func (e *Engine) loadPeople(ctx context.Context, root *os.Root, all []string, bad map[string]string) error {
	for _, a := range all {
		f, _, err := (&box{Root: root}).open("lists/" + a + ".json")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(f, mostPeople))
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		u, err := user.Lookup(listUser)
		if err != nil {
			if err = listsBase(ctx); err == nil {
				u, err = user.Lookup(listUser)
			}
			if err != nil {
				return err
			}
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		var people []core.ListMember
		if err = json.Unmarshal(raw, &people); err == nil {
			err = lists.PutPeople(listHome, a, people, uid, gid)
		}
		if err != nil {
			bad[a] = core.AsError(err).Msg.EN
		}
	}
	return nil
}

func loadNotes(ctx context.Context, root *os.Root, boxes []string, bad map[string]string) error {
	var have []string // names in the backup
	for _, a := range boxes {
		all, err := fs.ReadDir(root.FS(), "boxes/"+a)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, f := range all {
			if notes.Known(f.Name()) && f.Type().IsRegular() {
				have = append(have, a+"/"+f.Name())
			}
		}
	}
	if len(have) == 0 {
		return nil
	}
	if !hasNotes() {
		return core.Conflict(core.T("The pages for mail in the browser are not installed on this server, so calendars, contacts and settings of the mailboxes stayed in the backup.", "Tarayıcıdaki posta sayfaları bu sunucuda kurulu değil; posta kutularının takvimleri, kişileri ve ayarları yedekte kaldı."))
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() {
		t := tar.NewWriter(pw)
		pw.CloseWithError(func() error {
			for _, n := range have {
				if err := func() error {
					f, st, err := (&box{Root: root}).open("boxes/" + n)
					if err != nil {
						return err
					}
					defer f.Close()
					if err := t.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: st.Size()}); err != nil {
						return err
					}
					_, err = io.CopyN(t, f, st.Size())
					return err
				}(); err != nil {
					return err
				}
			}
			return t.Close()
		}())
	}()
	var out bytes.Buffer
	if err := notesTool(ctx, pr, &out, "load"); err != nil {
		return err
	}
	failed := map[string]string{}
	if err := json.Unmarshal(out.Bytes(), &failed); err != nil {
		return err
	}
	for a, why := range failed {
		bad[a] = why
	}
	return nil
}

// restoreDoors puts the certificates of mail domains in place before the server knows these domains.
func restoreDoors(root *os.Root, doors map[string]int64) error {
	for d, id := range doors {
		if name, err := core.Domain("domain", d); err != nil || name != d || id < 1 {
			return core.ErrDenied
		}
		key, err1 := root.ReadFile("doors/" + d + ".key")
		cert, err2 := root.ReadFile("doors/" + d + ".pem")
		if err1 != nil || err2 != nil || pair(string(cert), string(key)) != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(certDir(-id)), 0o755); err != nil {
			return err
		}
		if _, err := write(certDir(-id)+"/key.pem", string(key), 0o600); err != nil {
			return err
		}
		if _, err := write(certDir(-id)+"/full.pem", string(cert), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// forgetCubes deletes what webmail kept for all mailboxes of a domain.
func forgetCubes(ctx context.Context, domain string) {
	if hasNotes() && exists(cubeDB) {
		if err := notesTool(ctx, nil, io.Discard, "forget", domain); err != nil { // no reason to keep the letters
			slog.Error("webmail still knows mailboxes of a deleted domain", "domain", domain, "err", err)
		}
	}
}
