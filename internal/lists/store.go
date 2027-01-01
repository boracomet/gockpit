// Package lists sends letters to many: announcements, and groups of people who write to each other. Postfix starts it for
// a letter to a list and it ends with the letter, as a user of the system that owns nothing else.
package lists

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/boracomet/gockpit/internal/core"
)

// Settings is what the panel says about a list. It lies beside the files of the list, and only the system can change it.
type Settings struct {
	core.MailList
	Domain string `json:"domain"`
	Host   string `json:"host"` // the name of this mail server
	Lang   string `json:"lang"`
}

const (
	settingsFile = "list.json"
	MembersFile  = "members.json"
	asksDir      = "asks"
	outDir       = "out"
	askLife      = 7 * 24 * time.Hour
	mostAsks     = 300
	badDays      = 3                   // on so many days letters have to come back before somebody is paused
	badForget    = 20 * 24 * time.Hour // and not with more time than this in between
)

// List is one list on the disk.
type List struct {
	Settings
	dir string
	now func() time.Time
}

// Open opens the list with this address below home.
func Open(home, address string) (*List, error) {
	name, domain, _ := strings.Cut(address, "@")
	if _, err := core.Email("address", address); err != nil || core.MailLocal(name) != nil {
		return nil, core.ErrNotFound
	}
	l := &List{dir: filepath.Join(home, domain, name), now: time.Now}
	raw, err := os.ReadFile(filepath.Join(l.dir, settingsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, core.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &l.Settings); err != nil {
		return nil, err
	}
	for _, d := range []string{asksDir, outDir} {
		if err := os.MkdirAll(filepath.Join(l.dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *List) address(word string) string {
	if word != "" {
		word = "-" + word
	}
	return l.Name + word + "@" + l.Domain
}

// lock keeps two letters from changing the list at the same time.
func (l *List) lock() (func(), error) {
	f, err := os.OpenFile(filepath.Join(l.dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

func (l *List) put(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return l.putRaw(name, raw)
}

// putRaw writes a file so that it is there completely or not at all.
func (l *List) putRaw(name string, raw []byte) error {
	path := filepath.Join(l.dir, name)
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (l *List) get(name string, v any) error {
	raw, err := os.ReadFile(filepath.Join(l.dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func (l *List) members() (all []core.ListMember, err error) {
	if err = l.get(MembersFile, &all); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return all, err
}

func find(all []core.ListMember, address string) int {
	return slices.IndexFunc(all, func(m core.ListMember) bool { return m.Address == address })
}

// change works on the people of the list while nobody else does.
func (l *List) change(f func(all []core.ListMember) ([]core.ListMember, error)) error {
	free, err := l.lock()
	if err != nil {
		return err
	}
	defer free()
	all, err := l.members()
	if err != nil {
		return err
	}
	if all, err = f(all); err != nil {
		return err
	}
	slices.SortFunc(all, func(a, b core.ListMember) int { return strings.Compare(a.Address, b.Address) })
	return l.put(MembersFile, all)
}

var errFull = core.Conflict(core.Tf("A list has room for %d people.", "Bir listede en çok %d kişi olabilir.", core.MostMembers))

// People changes who is on the list and returns everybody.
func (l *List) People(in core.ListChange) (out core.ListPeople, err error) {
	if err := in.Check(); err != nil {
		return out, err
	}
	if len(in.Add)+len(in.Remove) > 0 {
		err = l.change(func(all []core.ListMember) ([]core.ListMember, error) {
			before := len(all)
			all = slices.DeleteFunc(all, func(m core.ListMember) bool { return slices.Contains(in.Remove, m.Address) })
			out.Removed = before - len(all)
			for _, a := range in.Add {
				if slices.Contains(core.ListNames(l.Name, l.Domain), a) {
					return nil, core.Bad("add", core.T("The list cannot be on itself.", "Liste kendi üyesi olamaz."))
				}
				if i := find(all, a); i >= 0 {
					all[i].Bad, all[i].LastBad, all[i].Paused = 0, 0, false
					continue
				}
				all = append(all, core.ListMember{Address: a, Since: l.now().Unix()})
				out.Added++
			}
			if len(all) > core.MostMembers {
				return nil, errFull
			}
			return all, nil
		})
		if err != nil {
			return out, err
		}
	}
	if out.Members, err = l.members(); err != nil {
		return out, err
	}
	if out.Members == nil {
		out.Members = []core.ListMember{}
	}
	if st, err := os.Stat(filepath.Join(l.dir, MembersFile)); err == nil {
		out.Changed = st.ModTime().Unix()
	}
	asks, err := l.asks()
	out.Waiting = len(asks)
	return out, err
}

// Asking: a letter that waits for an answer

type ask struct {
	Kind    string `json:"kind"` // join, leave or write
	Address string `json:"address"`
	At      int64  `json:"at"`
}

var reToken = regexp.MustCompile(`^[0-9a-f]{32}$`)

// asks returns those that wait and forgets the old ones.
func (l *List) asks() (map[string]ask, error) {
	files, err := os.ReadDir(filepath.Join(l.dir, asksDir))
	if err != nil {
		return nil, err
	}
	out := map[string]ask{}
	for _, f := range files {
		token, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !reToken.MatchString(token) {
			continue
		}
		var a ask
		if err := l.get(asksDir+"/"+f.Name(), &a); err != nil || l.now().Unix()-a.At > int64(askLife/time.Second) {
			l.forget(token)
			continue
		}
		out[token] = a
	}
	return out, nil
}

func (l *List) forget(token string) {
	for _, end := range []string{".json", ".eml"} {
		_ = os.Remove(filepath.Join(l.dir, asksDir, token+end))
	}
}

// newAsk keeps a question. token is "" when this address was asked the same a short while ago, or too many wait.
func (l *List) newAsk(kind, address string, letter []byte) (token string, err error) {
	free, err := l.lock()
	if err != nil {
		return "", err
	}
	defer free()
	all, err := l.asks()
	if err != nil {
		return "", err
	}
	recent := 0
	for _, a := range all {
		if a.Address == address && l.now().Unix()-a.At < 3600 {
			if recent++; a.Kind == kind && kind != "write" || recent >= 5 {
				return "", nil
			}
		}
	}
	if len(all) >= mostAsks {
		return "", nil
	}
	token = random(16)
	if letter != nil {
		if err := l.putRaw(asksDir+"/"+token+".eml", letter); err != nil {
			return "", err
		}
	}
	return token, l.put(asksDir+"/"+token+".json", ask{kind, address, l.now().Unix()})
}

// bounced notes that a letter to somebody came back.
func (l *List) bounced(address string) (paused bool, err error) {
	err = l.change(func(all []core.ListMember) ([]core.ListMember, error) {
		i := find(all, address)
		if i < 0 || all[i].Paused {
			return all, nil
		}
		m, now := &all[i], l.now()
		last := time.Unix(m.LastBad, 0)
		if m.LastBad != 0 && now.Sub(last) > badForget {
			m.Bad = 0
		}
		if m.Bad == 0 || last.UTC().Format(time.DateOnly) != now.UTC().Format(time.DateOnly) {
			m.Bad++
			m.LastBad = now.Unix()
		}
		m.Paused = m.Bad >= badDays
		paused = m.Paused
		return all, nil
	})
	return paused, err
}

// PutPeople puts back who is on the list with this address. The list itself may come afterwards. Like Write it is for root.
func PutPeople(home, address string, all []core.ListMember, uid, gid int) error {
	name, domain, _ := strings.Cut(address, "@")
	if a, err := core.Email("address", address); err != nil || a != address || core.MailLocal(name) != nil {
		return core.ErrNotFound
	}
	if len(all) > core.MostMembers {
		return errFull
	}
	seen := map[string]bool{}
	for _, m := range all {
		if a, err := core.Email("address", m.Address); err != nil || a != m.Address || seen[a] || slices.Contains(core.ListNames(name, domain), a) {
			return core.Bad("address", core.T("This list of people is damaged.", "Bu üye listesi bozuk."))
		}
		seen[m.Address] = true
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := folder(root, domain, name, uid, gid)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	// Like the program that sends letters: only one at a time changes who is on the list.
	lock, err := root.OpenFile(dir+"/lock", os.O_CREATE|os.O_RDWR|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := errors.Join(lock.Chown(uid, gid), unix.Flock(int(lock.Fd()), unix.LOCK_EX)); err != nil {
		return err
	}
	return replace(root, dir+"/"+MembersFile, raw, 0o600, uid, gid)
}

// folder makes the folder of a list, which belongs to the user of the lists. The one of its domain does not.
func folder(root *os.Root, domain, name string, uid, gid int) (string, error) {
	dir := domain + "/" + name
	for _, d := range []string{domain, dir} {
		if err := root.Mkdir(d, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return dir, errors.Join(root.Lchown(domain, system(), gid), root.Lchown(dir, uid, gid))
}

// system is the user the settings belong to.
func system() int {
	if os.Geteuid() != 0 { // tests
		return -1
	}
	return 0
}

// replace writes a file so that it is there completely or not at all.
func replace(root *os.Root, name string, raw []byte, mode os.FileMode, uid, gid int) error {
	tmp := name + ".new"
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Chown(uid, gid), f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

// Write puts the settings of a list on the disk. The engine does it, as root; the files of the list belong to uid and gid.
func Write(home string, s Settings, uid, gid int) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := folder(root, s.Domain, s.Name, uid, gid)
	if err != nil {
		return fmt.Errorf("list %s: %w", s.Name, err)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if old, err := root.ReadFile(dir + "/" + settingsFile); err == nil && string(old) == string(raw) {
		return nil
	}
	return replace(root, dir+"/"+settingsFile, raw, 0o640, system(), gid)
}
