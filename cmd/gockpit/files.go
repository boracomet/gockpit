package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/files"
)

// The file manager. A place is kahve.example/public/index.php, or sites/… in the account named by --user.

func fileCommands() []command {
	return []command{
		{"files [FOLDER] [--all] [--user EMAIL]", core.T("what is in a folder, such as kahve.example/public; --all shows hidden files", "bir klasörün içi, örneğin kahve.example/public; --all gizli dosyaları da gösterir"), fileList},
		{"files find FOLDER [NAME] [--text WORDS]", core.T("look for files by name or by the text in them", "dosyaları adına ya da içindeki metne göre ara"), fileFind},
		{"files info PLACE", core.T("everything about one file or folder, with its size", "bir dosya ya da klasörün bütün bilgileri ve boyutu"), fileInfo},
		{"files show FILE", core.T("the text of a file", "dosyanın metni"), fileShow},
		{"files edit FILE [--yes]", core.T("change a text in the editor of this machine; --yes saves in spite of a mistake or somebody else's change", "metni bu makinenin düzenleyicisinde değiştir; --yes hataya ya da başkasının değişikliğine rağmen kaydeder"), fileEdit},
		{"files get PLACE… [--to FILE]", core.T("bring a file here; a folder or several things come as one archive", "dosyayı buraya getir; klasör ya da birden fazla şey tek arşiv olarak gelir"), fileGet},
		{"files put FILE… FOLDER [--exists replace|both|skip]", core.T("send files and folders from here", "buradaki dosya ve klasörleri gönder"), filePut},
		{"files load ADDRESS FOLDER [--name NAME] [--exists replace|both|skip]", core.T("load a file from an https address", "bir https adresinden dosya indir"), fileLoad},
		{"files folder FOLDER", core.T("make a folder", "klasör oluştur"), fileFolder},
		{"files copy PLACE… FOLDER [--exists replace|both|skip]", core.T("copy into a folder, also into the one of another website", "bir klasöre kopyala, başka sitenin klasörü de olur"), fileCarry("copy")},
		{"files move PLACE… FOLDER [--exists replace|both|skip]", core.T("move into a folder", "bir klasöre taşı"), fileCarry("move")},
		{"files rename PLACE NAME", core.T("give a file or folder another name", "dosya ya da klasörün adını değiştir"), fileRename},
		{"files remove PLACE… [--forever --yes]", core.T("put into the bin; --forever deletes at once", "çöp kutusuna taşı; --forever hemen siler"), fileRemove},
		{"files bin [--user EMAIL]", core.T("what is in the bin", "çöp kutusunda ne var"), fileBin},
		{"files bin restore NUMBER… [--exists replace|both|skip]", core.T("put things back where they were", "eski yerine geri koy"), fileBinDo("restore")},
		{"files bin empty --yes [NUMBER…]", core.T("delete what is in the bin for good", "çöp kutusundakileri kalıcı olarak sil"), fileBinDo("empty")},
		{"files pack ARCHIVE PLACE… [--exists replace|both]", core.T("make an archive: name.zip, name.tar.gz or name.tar.zst", "arşiv yap: ad.zip, ad.tar.gz ya da ad.tar.zst"), filePack},
		{"files look ARCHIVE", core.T("what is in an archive", "arşivin içinde ne var"), fileLook},
		{"files unpack ARCHIVE [FOLDER] [--exists replace|both|skip]", core.T("unpack an archive, beside it when no folder is given", "arşivi aç, klasör yazılmazsa yanına"), fileUnpack},
		{"files rights PLACE MODE [--deep]", core.T("who may read and write it, such as 644; --deep takes everything below along", "kim okuyup yazabilir, örneğin 644; --deep altındaki her şeyi de değiştirir"), fileRights},
		{"files own PLACE…", core.T("give files that belong to somebody else back to the account", "başkasına ait dosyaları hesaba geri ver"), fileOwn},
	}
}

// place finds out whose files are meant. A first word that is a website stands for its folder.
func (c *cmd) place(s string) (user int64, p string, err error) {
	if who := c.get("user"); who != "" {
		t, err := c.person(who)
		if err != nil {
			return 0, "", err
		}
		user = t.ID
	}
	p = strings.TrimPrefix(path.Clean("/"+s), "/")
	head, rest, _ := strings.Cut(p, "/")
	if !strings.Contains(head, ".") || strings.HasPrefix(head, ".") {
		return user, p, nil
	}
	x, err := c.site(head)
	if err != nil {
		return 0, "", err
	}
	if user != 0 && user != x.User {
		return 0, "", none("There is no website", "Böyle bir web sitesi yok:", head)
	}
	return x.User, path.Join("sites", x.Dir, rest), nil
}

// who gives the own account its number as well.
func (c *cmd) who(user int64) int64 {
	if user != 0 {
		return user
	}
	var me struct {
		User int64 `json:"user"`
	}
	_ = c.Get(c, fileAt("", 0, "path", "."), &me) // without a home there are no files either
	return me.User
}

// filePlaces does the same for several, which have to belong together.
func (c *cmd) filePlaces(all []string) (user int64, out []string, err error) {
	for i, s := range all {
		u, p, err := c.place(s)
		if err != nil {
			return 0, nil, err
		}
		if i > 0 && c.who(u) != c.who(user) {
			return 0, nil, say("Take the files of one account at a time.", "Her seferinde tek bir hesabın dosyalarını alın.")
		}
		user, out = u, append(out, p)
	}
	return user, out, nil
}

func fileAt(what string, user int64, kv ...string) string {
	q := url.Values{}
	if user != 0 {
		q.Set("user", id(user))
	}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Add(kv[i], kv[i+1])
	}
	return "/files" + what + "?" + q.Encode()
}

// asked explains how to answer when a name is there.
func asked(err error) error {
	var e *core.Error
	if errors.As(err, &e) && e.Code == "exists" {
		return errors.New(e.Msg.In(locale) + " " + tr("Add --exists replace, both or skip.", "--exists replace, both ya da skip ekleyin."))
	}
	return err
}

// fileDo sends an action and says where things are now.
func (c *cmd) fileDo(op string, user int64, in map[string]any) error {
	if e := c.get("exists"); e != "" {
		in["exists"] = e
	}
	d, err := c.Post(c, fileAt("/"+op, user), in)
	return asked(c.done(d, err))
}

func modeOf(f files.File) string {
	kind := "-"
	switch {
	case f.Link:
		kind = "l"
	case f.Dir:
		kind = "d"
	case f.Odd:
		kind = "?"
	}
	return kind + " " + f.Mode
}

func nameOf(f files.File) string {
	n := files.Look(f.Name)
	if f.Dir && !f.Link {
		n += "/"
	}
	if f.Link {
		if n += " → " + files.Look(f.To); f.Lost {
			n += " " + tr("(leads nowhere)", "(kopuk)")
		}
	}
	return n
}

func bytesOf(f files.File) string {
	if f.Dir {
		return ""
	}
	return size(f.Size)
}

func fileList(c *cmd) error {
	at := "sites"
	if len(c.args) > 0 {
		at = c.args[0]
	}
	user, p, err := c.place(at)
	if err != nil {
		return err
	}
	var f files.Folder
	if err := c.Get(c, fileAt("", user, "path", cmp.Or(p, ".")), &f); err != nil {
		return err
	}
	rows := [][]string{}
	for _, x := range f.Files {
		if !c.on("all") && strings.HasPrefix(x.Name, ".") {
			continue
		}
		rows = append(rows, []string{modeOf(x), bytesOf(x), when(x.At), nameOf(x)})
	}
	return c.show(f, nil, rows)
}

func fileFind(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	var out files.Hits
	if err := c.Get(c, fileAt("/find", user, "path", p, "name", strings.Join(c.args[1:], " "), "text", c.get("text")), &out); err != nil {
		return err
	}
	rows := [][]string{}
	for _, h := range out.Hits {
		at := files.Look(h.Path)
		if h.Line > 0 {
			at += ":" + strconv.Itoa(h.Line)
		}
		rows = append(rows, []string{at, bytesOf(h.File), files.Look(h.Text)})
	}
	if err := c.show(out, nil, rows); err != nil || !out.More || c.on("json") {
		return err
	}
	fmt.Println(tr("There is more. Look in a smaller folder.", "Daha fazlası var. Daha küçük bir klasörde arayın."))
	return nil
}

func fileInfo(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		files.Info
		Size files.Size `json:"all"`
	}
	if err := c.Get(c, fileAt("/info", user, "path", p), &v.Info); err != nil {
		return err
	}
	if err := c.Get(c, fileAt("/size", user, "path", p), &v.Size); err != nil {
		return err
	}
	rows := [][]string{{tr("name", "ad"), nameOf(v.File)}, {tr("place", "yer"), files.Look(v.Path)}, {tr("size", "boyut"), size(v.Size.Bytes)}}
	if v.Dir {
		rows = append(rows, []string{tr("in it", "içinde"), fmt.Sprintf(tr("%d files, %d folders", "%d dosya, %d klasör"), v.Size.Files, v.Size.Folders)})
	}
	rows = append(rows, []string{tr("rights", "izinler"), v.Mode}, []string{tr("changed", "değişti"), when(v.At)})
	if v.Owner != "" {
		rows = append(rows, []string{tr("belongs to", "sahibi"), v.Owner})
	}
	return c.show(v, nil, rows)
}

func fileShow(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	var t files.Text
	if err := c.Get(c, fileAt("/edit", user, "path", p), &t); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(t, nil, nil)
	}
	if out, err := os.Stdout.Stat(); err == nil && out.Mode()&os.ModeCharDevice != 0 {
		t.Text = calm(t.Text)
	}
	_, err = fmt.Print(t.Text)
	return err
}

func fileEdit(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	d, err := c.Draft(c, user, p)
	if err != nil {
		return err
	}
	e, err := d.Editor()
	if err != nil {
		d.Close()
		return err
	}
	e.Stdin, e.Stdout, e.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := e.Run(); err != nil {
		d.Close()
		return say("The editor ended with a mistake, so nothing was saved.", "Düzenleyici hatayla kapandı, hiçbir şey kaydedilmedi.")
	}
	if is, err := d.Changed(); err != nil || !is {
		d.Close()
		fmt.Println("● " + tr("Nothing changed.", "Değişiklik yok."))
		return err
	}
	done, err := d.Save(c, c.on("yes"))
	if err != nil {
		var e *core.Error
		if errors.As(err, &e) {
			err = errors.New(e.Msg.In(locale)) // the text is not lost, so it says where it is
		}
		return fmt.Errorf("%w\n  %s %s", err, tr("Your text is in", "Metniniz burada:"), d.File())
	}
	d.Close()
	return c.done(done, nil)
}

// calm takes out what a terminal would obey. The file belongs to a customer, and the person who reads it may be root.
func calm(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (r < 32 || r >= 127 && r < 160) {
			return '\uFFFD'
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}

// meter shows how far something is, on one line that is written again and again. It only speaks to people.
func meter() func(done, all int64, what string) {
	st, err := os.Stderr.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return func(int64, int64, string) {}
	}
	var last time.Time
	shown := false
	return func(done, all int64, what string) {
		if what == "" && all == 0 {
			if shown {
				fmt.Fprint(os.Stderr, "\r\x1b[K")
			}
			return
		}
		if time.Since(last) < 200*time.Millisecond {
			return
		}
		last, shown = time.Now(), true
		if len([]rune(what)) > 50 {
			what = "…" + string([]rune(what)[len([]rune(what))-49:])
		}
		how := size(done)
		if all > 0 {
			how = fmt.Sprintf("%3d %%", min(100*done/all, 100))
		}
		fmt.Fprintf(os.Stderr, "\r\x1b[K◐ %s  %s", how, what)
	}
}

type measured struct {
	io.Reader
	n, all int64
	what   string
	tell   func(done, all int64, what string)
}

func (m *measured) Read(b []byte) (int, error) {
	n, err := m.Reader.Read(b)
	m.n += int64(n)
	m.tell(m.n, m.all, m.what)
	return n, err
}

func fileGet(c *cmd) error {
	user, all, err := c.filePlaces(c.args)
	if err != nil {
		return err
	}
	one := false
	if len(all) == 1 {
		var i files.Info
		if err := c.Get(c, fileAt("/info", user, "path", all[0]), &i); err != nil {
			return err
		}
		one = !i.Dir
	}
	to := c.get("to")
	name := strings.NewReplacer("/", "_", "\\", "_").Replace(files.Look(path.Base(all[0])))
	at := fileAt("/get", user, "path", all[0])
	if !one {
		kind := files.KindOf(to)
		if kind == "" {
			kind = "zip"
		}
		kv := []string{"kind", kind}
		for _, p := range all {
			kv = append(kv, "path", p)
		}
		at, name = fileAt("/all", user, kv...), name+"."+kind
	}
	if to == "" {
		to = name
	} else if st, err := os.Stat(to); err == nil && st.IsDir() {
		to = filepath.Join(to, name)
	}
	res, err := c.Stream(c, http.MethodGet, at, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if to == "-" {
		_, err := io.Copy(os.Stdout, res.Body)
		return err
	}
	// Never over something that is there: this may be root, in a folder where others can lay links.
	f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return errors.New(to + " " + tr("is already here. Choose another name with --to.", "burada zaten var. --to ile başka bir ad seçin."))
	} else if err != nil {
		return err
	}
	tell := meter()
	_, err = io.Copy(f, &measured{Reader: res.Body, all: res.ContentLength, what: name, tell: tell})
	tell(0, 0, "")
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(to)
		return say("The connection broke, so nothing was kept.", "Bağlantı koptu, hiçbir şey saklanmadı.")
	}
	if c.on("json") {
		return c.show(map[string]string{"file": to}, nil, nil)
	}
	fmt.Println("● " + to)
	return nil
}

type sending struct {
	here, to string
	size     int64
}

func filePut(c *cmd) error {
	last := len(c.args) - 1
	user, to, err := c.place(c.args[last])
	if err != nil {
		return err
	}
	var all []sending
	folders := []string{}
	left := 0
	for _, a := range c.args[:last] {
		full, err := filepath.Abs(a)
		if err != nil {
			return err
		}
		base := filepath.Base(full)
		if st, err := os.Stat(full); err != nil {
			return errors.New(a + ": " + tr("There is no such file here.", "Burada böyle bir dosya yok."))
		} else if st.Mode().IsRegular() {
			all = append(all, sending{full, files.Show(base), st.Size()})
			continue
		}
		err = filepath.WalkDir(full, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(full, p)
			if err != nil {
				return err
			}
			rel = files.Show(path.Join(base, filepath.ToSlash(rel)))
			switch {
			case d.IsDir():
				folders = append(folders, rel)
			case d.Type().IsRegular():
				st, err := d.Info()
				if err != nil {
					return err
				}
				all = append(all, sending{p, rel, st.Size()})
			default:
				left++ // a link could lead anywhere on this machine
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	exists := c.get("exists")
	if exists == "" { // ask before anything is sent and not in the middle
		for part := range slices.Chunk(all, 500) {
			names := []string{}
			for _, s := range part {
				names = append(names, s.to)
			}
			var there struct {
				Data []string `json:"data"`
			}
			if err := c.Do(c, http.MethodPost, fileAt("/clash", user), map[string]any{"to": to, "paths": names, "deep": true}, &there); err != nil {
				return err
			}
			if len(there.Data) > 0 {
				return asked(&core.Error{Code: "exists", Msg: core.Tf("%s is already there.", "%s zaten var.", files.Look(there.Data[0]))})
			}
		}
	}
	for _, d := range folders { // empty ones as well
		var e *core.Error
		if _, err := c.Post(c, fileAt("/mkdir", user), map[string]string{"path": path.Join(to, d)}); err != nil && (!errors.As(err, &e) || e.Code != "exists") {
			return err
		}
	}
	tell := meter()
	var sum int64
	for i, s := range all {
		if err := c.putOne(user, s, path.Join(to, s.to), exists, i+1, len(all), tell); err != nil {
			tell(0, 0, "")
			return asked(fmt.Errorf("%s: %w", files.Look(s.to), err))
		}
		sum += s.size
	}
	tell(0, 0, "")
	if c.on("json") {
		return c.show(map[string]any{"files": len(all), "bytes": sum, "out": left}, nil, nil)
	}
	fmt.Printf("● "+tr("%d files, %s", "%d dosya, %s")+"\n", len(all), size(sum))
	if left > 0 {
		fmt.Printf("  "+tr("%d links or special files were left out.", "%d bağlantı ya da özel dosya atlandı.")+"\n", left)
	}
	return nil
}

func (c *cmd) putOne(user int64, s sending, to, exists string, n, all int, tell func(int64, int64, string)) error {
	f, err := os.Open(s.here)
	if err != nil {
		return err
	}
	defer f.Close()
	res, err := c.Stream(c, http.MethodPut, fileAt("/put", user, "path", to, "exists", exists), &measured{Reader: f, all: s.size, what: fmt.Sprintf("%d/%d  %s", n, all, files.Look(s.to)), tell: tell})
	if err != nil {
		return err
	}
	return res.Body.Close()
}

func fileLoad(c *cmd) error {
	user, to, err := c.place(c.args[1])
	if err != nil {
		return err
	}
	return c.fileDo("fetch", user, map[string]any{"url": c.args[0], "to": to, "name": c.get("name")})
}

func fileFolder(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	return c.fileDo("mkdir", user, map[string]any{"path": p})
}

func fileCarry(op string) func(*cmd) error {
	return func(c *cmd) error {
		last := len(c.args) - 1
		user, from, err := c.filePlaces(c.args[:last])
		if err != nil {
			return err
		}
		into, to, err := c.place(c.args[last])
		if err != nil {
			return err
		}
		in := map[string]any{"paths": from, "to": to}
		if into != user {
			if into = c.who(into); into != c.who(user) {
				in["into"] = into
			}
		}
		return c.fileDo(op, user, in)
	}
}

func fileRename(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	name := strings.Join(c.args[1:], " ")
	if strings.Contains(name, "/") {
		return say("Write only the new name. To put it elsewhere, use files move.", "Yalnızca yeni adı yazın. Başka yere koymak için files move kullanın.")
	}
	return c.fileDo("move", user, map[string]any{"path": p, "to": path.Join(path.Dir(p), name)})
}

func fileRemove(c *cmd) error {
	user, all, err := c.filePlaces(c.args)
	if err != nil {
		return err
	}
	if c.on("forever") && !c.on("yes") {
		return say("This cannot be undone. Add --yes when you are sure.", "Bu geri alınamaz. Eminseniz --yes ekleyin.")
	}
	return c.fileDo("remove", user, map[string]any{"paths": all, "forever": c.on("forever")})
}

func (c *cmd) bin() (user int64, all []files.Gone, err error) {
	if user, _, err = c.place(""); err != nil {
		return 0, nil, err
	}
	var v struct {
		Files []files.Gone `json:"files"`
	}
	err = c.Get(c, fileAt("/bin", user), &v)
	return user, v.Files, err
}

func fileBin(c *cmd) error {
	_, all, err := c.bin()
	if err != nil {
		return err
	}
	rows := [][]string{}
	for i, g := range all {
		n := files.Look(g.Name)
		if g.Dir {
			n += "/"
		}
		rows = append(rows, []string{strconv.Itoa(i + 1), when(g.At), size(g.Size), n, files.Look(g.From)})
	}
	return c.show(all, []string{tr("NUMBER", "NUMARA"), tr("DELETED", "SİLİNDİ"), tr("SIZE", "BOYUT"), tr("NAME", "AD"), tr("WAS IN", "YERİ")}, rows)
}

func fileBinDo(op string) func(*cmd) error {
	return func(c *cmd) error {
		user, all, err := c.bin()
		if err != nil {
			return err
		}
		ids := []string{}
		for _, a := range c.args {
			n, err := strconv.Atoi(a)
			switch {
			case slices.ContainsFunc(all, func(g files.Gone) bool { return g.ID == a }):
				ids = append(ids, a)
			case err == nil && n > 0 && n <= len(all):
				ids = append(ids, all[n-1].ID)
			default:
				return none("There is nothing in the bin with the number", "Çöp kutusunda bu numarayla bir şey yok:", a)
			}
		}
		return c.fileDo(op, user, map[string]any{"paths": ids})
	}
}

func filePack(c *cmd) error {
	user, all, err := c.filePlaces(c.args)
	if err != nil {
		return err
	}
	if files.KindOf(all[0]) == "" {
		return say("The archive needs an ending: .zip, .tar.gz or .tar.zst", "Arşivin bir uzantısı olmalı: .zip, .tar.gz ya da .tar.zst")
	}
	return c.fileDo("pack", user, map[string]any{"to": all[0], "paths": all[1:]})
}

func fileLook(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	var v files.Peek
	if err := c.Get(c, fileAt("/peek", user, "path", p), &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, e := range v.Files {
		n := files.Look(e.Name)
		if e.To != "" {
			n += " → " + files.Look(e.To)
		}
		s := size(e.Size)
		if e.Dir {
			n, s = strings.TrimSuffix(n, "/")+"/", ""
		}
		rows = append(rows, []string{s, when(e.At), n})
	}
	if err := c.show(v, nil, rows); err != nil || c.on("json") {
		return err
	}
	fmt.Printf(tr("%d files, %s when unpacked", "%d dosya, açılınca %s")+"\n", v.Count, size(v.Bytes))
	return nil
}

func fileUnpack(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]any{"path": p}
	if len(c.args) > 1 {
		u, to, err := c.place(c.args[1])
		if err != nil {
			return err
		}
		if u != user {
			return say("Unpack it in the same account, then move it.", "Aynı hesapta açın, sonra taşıyın.")
		}
		in["to"] = to
	}
	return c.fileDo("unpack", user, in)
}

func fileRights(c *cmd) error {
	user, p, err := c.place(c.args[0])
	if err != nil {
		return err
	}
	return c.fileDo("chmod", user, map[string]any{"path": p, "mode": c.args[1], "deep": c.on("deep")})
}

func fileOwn(c *cmd) error {
	user, all, err := c.filePlaces(c.args)
	if err != nil {
		return err
	}
	return c.fileDo("own", user, map[string]any{"paths": all})
}
