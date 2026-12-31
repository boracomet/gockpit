package foreign

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// each calls f for the settings files of programs in a folder, not too deep and not in folders full of other people's code.
func each(root *os.Root, at string, deep int, f func(name string)) {
	d, err := root.Open(at)
	if err != nil {
		return
	}
	all, err := d.ReadDir(20_000)
	_ = d.Close()
	if err != nil {
		return
	}
	slices.SortFunc(all, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range all {
		if e.Type().IsRegular() && slices.Contains(configs, e.Name()) {
			f(at + "/" + e.Name())
		}
	}
	for _, e := range all {
		if e.IsDir() && deep < deepest && !slices.Contains([]string{"node_modules", "vendor", "wp-content", "wp-includes", "wp-admin", "cache", "uploads", ".git", "language", "media", "tmp", "storage"}, e.Name()) {
			each(root, at+"/"+e.Name(), deep+1, f)
		}
	}
}

// Fit gives what was found the names of an account here, also inside the settings of its programs: databases and their
// users begin with the name of the account, folders lie below /home/ACCOUNT/sites. Names in taken are in use there. It
// may run again: for the same account nothing changes any more.
func Fit(dir, account string, taken []string) (core.Found, error) {
	var f core.Found
	if err := core.AccountName(account); err != nil {
		return f, err
	}
	root, err := os.OpenRoot(path.Join(dir, files))
	if err != nil {
		return f, core.ErrNotFound.With(err)
	}
	defer root.Close()
	if err := json.Unmarshal(small(root, "meta/found.json", 64<<20), &f); err != nil {
		return f, core.ErrNotFound.With(err)
	}
	if f.Account == account {
		return f, nil
	}
	var words struct {
		DB map[string]string `json:"db"`
	}
	if err := json.Unmarshal(small(root, "meta/secrets.json", 64<<20), &words); err != nil {
		return f, err
	}
	p := &f.Parcel
	names, hashes := map[string]string{}, map[string]string{} // old and new
	given := map[string]bool{}
	name := func(old string) string {
		if n := names[old]; n != "" {
			return n
		}
		n := NewName(account, f.Name, old)
		for i := 2; given[n] || slices.Contains(taken, n); i++ {
			n = NewName(account, f.Name, old)
			n = n[:min(len(n), 44)] + "_" + itoa(int64(i))
		}
		names[old], given[n] = n, true
		return n
	}
	for i := range p.Databases {
		d := &p.Databases[i]
		was := *d
		d.Name = name(was.Name)
		if was.User != "" {
			// The user of a database often has its name. The two do not get in each other's way.
			if d.User = names[was.User]; d.User == "" {
				given[NewName(account, f.Name, was.User)] = false
				d.User = name(was.User)
			}
			if h := words.DB[d.Engine+" "+was.User]; h != "" {
				hashes[d.Engine+" "+d.User] = h
			}
		} else {
			d.User = d.Name
		}
		if was.File() != d.File() {
			if err := root.Rename("meta/databases/"+was.File(), "meta/databases/"+d.File()); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return f, err
			}
		}
	}
	paths := map[string]string{}
	for i := range f.Moved {
		m := &f.Moved[i]
		if j := slices.IndexFunc(p.Sites, func(s core.ParcelSite) bool { return s.ID == m.Site }); j >= 0 {
			to := path.Join("/home", account, "sites", p.Sites[j].Dir, m.To)
			paths[m.From] = to
		}
	}
	for i := range p.Jobs {
		p.Jobs[i].Command = newPaths(p.Jobs[i].Command, paths)
	}
	for i := range p.FTP {
		n := p.FTP[i].Name
		if old := f.Account; old != "" {
			n = strings.TrimPrefix(n, old+"-")
		}
		n = account + "-" + strings.TrimPrefix(n, account+"-")
		for k := 2; slices.Contains(taken, n) || slices.ContainsFunc(p.FTP[:i], func(o core.FTPUser) bool { return o.Name == n }); k++ {
			n = strings.TrimSuffix(n, "-"+itoa(int64(k-1))) + "-" + itoa(int64(k))
		}
		p.FTP[i].Name = n
	}
	for _, s := range p.Sites {
		each(root, "home/sites/"+s.Dir, 0, func(file string) {
			old := small(root, file, 1<<20)
			text := newNames(newPaths(string(old), paths), names)
			if len(old) == 0 || text == string(old) {
				return
			}
			st, err := root.Stat(file)
			if err != nil {
				return
			}
			// The file may have a second name elsewhere, so it is written anew instead of changed.
			_ = root.Remove(file + ".new-home")
			if root.WriteFile(file+".new-home", []byte(text), st.Mode().Perm()) == nil {
				_ = root.Rename(file+".new-home", file)
			}
		})
	}
	// From now on these are the old names and folders.
	for i := range f.Moved {
		if to := paths[f.Moved[i].From]; to != "" {
			f.Moved[i].From = to
		}
	}
	for i, l := range f.Lost {
		if n := names[l]; n != "" {
			f.Lost[i] = n
		}
	}
	f.Name, f.Account, p.Account = account, account, account
	for n, v := range map[string]any{"account.json": p, "secrets.json": map[string]any{"db": hashes}, "found.json": f} {
		b, err := json.Marshal(v)
		if err != nil {
			return f, err
		}
		if err := root.WriteFile("meta/"+n, b, 0o600); err != nil {
			return f, err
		}
	}
	return f, nil
}

// newPaths changes the names of folders, the longest first. Each place of the text is changed once.
func newPaths(text string, paths map[string]string) string {
	from := sorted(paths)
	slices.SortFunc(from, func(a, b string) int { return len(b) - len(a) })
	var b strings.Builder
	for i := 0; i < len(text); {
		if text[i] == '/' && (i == 0 || !pathByte(text[i-1])) {
			hit := false
			for _, f := range from {
				if strings.HasPrefix(text[i:], f) && (i+len(f) == len(text) || !pathByte(text[i+len(f)])) {
					b.WriteString(paths[f])
					i += len(f)
					hit = true
					break
				}
			}
			if hit {
				continue
			}
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

var reHostLine = regexp.MustCompile(`(?i)^\s*(?:define\(\s*['"]DB_HOST['"]\s*,|DB_HOST\s*=)`)

// newNames changes the names of databases and their users where they stand as a whole value, and only in lines that are
// about a database.
func newNames(text string, names map[string]string) string {
	if len(names) == 0 {
		return text
	}
	var b strings.Builder
	for l := range strings.Lines(text) {
		if len(l) < 4000 && reAsk.MatchString(l) {
			l = replaceWhole(l, names)
			if v := value(strings.TrimSpace(l)); reHostLine.MatchString(l) && v != "" && v != "localhost" && v != "127.0.0.1" {
				l = strings.Replace(l, v, "localhost", 1)
			}
		}
		b.WriteString(l)
	}
	return b.String()
}

func replaceWhole(l string, names map[string]string) string {
	from := sorted(names)
	slices.SortFunc(from, func(a, b string) int { return len(b) - len(a) })
	var b strings.Builder
	for i := 0; i < len(l); {
		hit := false
		if i > 0 && strings.IndexByte(`'"=/>:`, l[i-1]) >= 0 {
			for _, f := range from {
				if strings.HasPrefix(l[i:], f) && (i+len(f) == len(l) || strings.IndexByte(`'"<;?:@& `+"\r\n\t", l[i+len(f)]) >= 0) && !keyAt(l, i, i+len(f)) {
					b.WriteString(names[f])
					i += len(f)
					hit = true
					break
				}
			}
		}
		if !hit {
			b.WriteByte(l[i])
			i++
		}
	}
	return b.String()
}

// keyAt tells whether a word is a key and not a value: 'user' => 'user'.
func keyAt(l string, from, to int) bool {
	rest := strings.TrimLeft(strings.TrimLeft(l[to:], `'"`), " \t")
	return strings.HasPrefix(rest, "=>") || strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "]") || strings.HasPrefix(rest, ":") && from > 0 && l[from-1] != '/' && l[from-1] != ':'
}
