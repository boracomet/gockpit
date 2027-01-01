package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/crate"
)

// Files in the folders of a container can belong to any of its users. A backup has their numbers as this server sees
// them, and what comes back is written by the customer alone. So a restore goes like this: the container rests, its files
// become the customer's own, the backup is unpacked, and then every file gets its user back, counted from the first
// number the account has here.

// crateUsers are the ones an account had when a backup was made.
type crateUsers struct {
	UID  int `json:"uid"`
	From int `json:"from"`
}

const numbersFile = "users.json"

// inside turns a number of the server into the one the container knows. The customer is 0, and so is everybody strange.
func (n crateUsers) inside(id int) int {
	if n.From > 0 && id >= n.From && id < n.From+rangeSize {
		return id - n.From + 1
	}
	return 0
}

// packCrates adds to a backup which version of its image every container runs, and the numbers of the users.
func packCrates(ctx context.Context, dir string, p *core.Parcel) error {
	some := false
	for _, x := range p.Sites {
		if x.Kind != core.KindContainer {
			continue
		}
		some = true
		if err := copyPlain(imagesFile(x.ID), dir+"/sites/"+siteName(x.ID)+"/images.json"); err != nil {
			return err
		}
	}
	if !some || !exists(podman) {
		return nil
	}
	uid, _, err := idsOf(p.Account)
	if err != nil {
		return err
	}
	from, err := rangeOf(ctx, p.Account)
	if err != nil {
		return err
	}
	b, err := json.Marshal(crateUsers{UID: uid, From: from})
	if err != nil {
		return err
	}
	return os.WriteFile(dir+"/"+numbersFile, b, 0o600)
}

// stillMost is how long a site may stand still for a backup.
const stillMost = 5 * time.Minute

// still holds the sites of an account with several containers in place while their files are read, so that the files of a
// database in one of them are all from the same moment. What comes back from that is like after a power cut, which every
// database knows how to deal with. The function that is returned lets them go on.
func still(ctx context.Context, account string, log func(string)) func() {
	sites, err := cratesOf(account, func(string) bool { return true })
	if err != nil {
		return func() {}
	}
	held := []string{}
	for _, s := range sites {
		if state, _ := unitNow(ctx, &s); len(s.Container.Beside) > 0 && state == "active" && systemctl(ctx, "freeze", s.Unit()) == nil {
			held = append(held, s.Unit())
		}
	}
	if len(held) == 0 {
		return func() {}
	}
	later := context.WithoutCancel(ctx)
	letGo := sync.OnceFunc(func() {
		for _, u := range held {
			_ = systemctl(later, "thaw", u)
		}
	})
	t := time.AfterFunc(stillMost, func() {
		letGo()
		log("▲ " + core.T("Reading takes long, so the containers go on. Their databases may not be whole in this backup; the next one is faster.", "Okuma uzun sürüyor, kapsayıcılar devam ediyor. Veritabanları bu yedekte eksik olabilir; sonraki yedek daha hızlıdır.").EN)
	})
	return func() {
		t.Stop()
		letGo()
	}
}

// restoreImage says which version of its image a site shall run, before the site is told about its settings. The image
// itself is fetched then. alone is for a site whose settings stay: another image may stand in them by now.
func restoreImage(root *os.Root, old string, id int64, alone bool) error {
	raw, err := root.ReadFile("sites/" + old + "/images.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var then images
	if err := json.Unmarshal(raw, &then); err != nil {
		return err
	}
	if _, err := core.ImageAt(then.Now.Name, then.Now.Digest); err != nil || !reImageID.MatchString(then.Now.ID) {
		return nil //nolint:nilerr // it never had one
	}
	now := imagesOf(id)
	for name, i := range then.Beside {
		if _, err := core.ImageAt(i.Name, i.Digest); err != nil || !reImageID.MatchString(i.ID) || now.Beside[name].ID != "" && now.Beside[name].Name != i.Name {
			continue
		}
		if now.Beside == nil {
			now.Beside = map[string]image{}
		}
		now.Beside[name] = i
	}
	if now.Now.ID == then.Now.ID || alone && now.Now.Name != then.Now.Name {
		if len(then.Beside) > 0 && now.Now.ID != "" {
			return now.save(id)
		}
		return nil
	}
	if now.Now.ID == "" {
		return images{Now: then.Now, Beside: now.Beside}.save(id)
	}
	return images{Now: then.Now, Before: now.Now, Beside: now.Beside}.save(id)
}

// cratesOf are the sites of an account with a container. in chooses by folder.
func cratesOf(account string, in func(dir string) bool) ([]core.Site, error) {
	if !exists(podman) {
		return nil, nil
	}
	all, err := loadAll[core.Site]("sites")
	return slices.DeleteFunc(all, func(s core.Site) bool {
		return s.Account != account || s.Kind != core.KindContainer || !exists(siteDir(&s)) || !in(s.Dir)
	}), err
}

// aroundCrates runs work, which writes files of these sites as the customer. from is the folder of a site in the backup.
func aroundCrates(ctx context.Context, src *Source, sites []core.Site, from func(dir string) string, work func() error) (err error) {
	if len(sites) == 0 {
		return work()
	}
	later := context.WithoutCancel(ctx)
	for _, s := range sites {
		defer lockCrate(s.ID)()
		if state, _ := unitNow(ctx, &s); state == "active" || state == "activating" {
			if err := systemctl(ctx, "stop", s.Unit()); err != nil {
				return err
			}
			defer func() { err = errors.Join(err, systemctl(later, "start", s.Unit())) }()
		}
		// What cannot be taken over makes the work itself fail, and that says it better.
		if err := inFolder(ctx, &s, []string{"/bin/sh", "-c", `find . -mindepth 1 -path ./.home/.cache -prune -o \( ! -uid 0 -o ! -gid 0 \) -exec chown -hf 0:0 {} + ; true`}, nil); err != nil {
			return err
		}
	}
	err = work()
	for _, s := range sites {
		err = errors.Join(err, giveBack(later, src, "/home/"+from(s.Dir), &s, "."))
	}
	return err
}

// inFolder runs a program in the folder of a site as the customer with all users of the container.
func inFolder(ctx context.Context, s *core.Site, args []string, in io.Reader) error {
	c, err := crateOf(ctx, s)
	if err != nil {
		return err
	}
	c.Args = args
	return inCrate(ctx, s, c, in, nil, nil)
}

// giveBack gives the files that came from the folder from of a backup to the users they had. to is where they are now,
// below the folder of the site.
func giveBack(ctx context.Context, src *Source, from string, s *core.Site, to string) error {
	if src.Stage != "" {
		return nil // comes from another panel, and none of them has containers
	}
	var b bytes.Buffer
	var then crateUsers
	meta, _, err := src.look(ctx, src.Snap, "/meta")
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(meta, func(e Entry) bool { return e.Name == numbersFile }) {
		return nil // made before the account had containers
	}
	if err := src.file(ctx, "/meta/"+numbersFile, &b); err != nil {
		return err
	}
	if err := json.Unmarshal(b.Bytes(), &then); err != nil {
		return err
	}
	from = path.Clean(from)
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(src.do(ctx, false, job{out: pw}, "ls", "--no-lock", "--recursive", src.Snap, from))
	}()
	defer pr.Close()
	var list bytes.Buffer // only what does not belong to the customer, which is little in most folders
	out := json.NewEncoder(&list)
	for d := json.NewDecoder(pr); ; {
		var n struct {
			Type, Path string
			UID, GID   int
			Mode       fs.FileMode
			Kind       string `json:"struct_type"`
		}
		if err := d.Decode(&n); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		if o, ok := ownerOf(then, n.Type, n.Path, n.UID, n.GID, n.Mode, from, to); ok && n.Kind == "node" {
			if err := out.Encode(o); err != nil {
				return err
			}
		}
	}
	if list.Len() == 0 {
		return nil
	}
	return inFolder(ctx, s, []string{"/usr/local/bin/" + brand.Bin, "crate", crate.Owners}, &list)
}

// ownerOf says what is to be done with one file of a backup. Nothing when it is the customer's own.
func ownerOf(then crateUsers, kind, at string, uid, gid int, mode fs.FileMode, from, to string) (o crate.Owner, ok bool) {
	o.UID, o.GID = then.inside(uid), then.inside(gid)
	rel, below := strings.CutPrefix(at, from)
	if !below || rel != "" && rel[0] != '/' || o.UID == 0 && o.GID == 0 {
		return o, false
	}
	if o.Path = path.Join(to, strings.TrimPrefix(rel, "/")); o.Path == "." {
		return o, false // the folder of the site belongs to the customer and the web server
	}
	if kind != "symlink" {
		o.Mode = mode & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	}
	return o, true
}

// crateAt finds the site with a container a path below the home folder lies in, and the rest of the path. Its own folder
// alone does not count.
func crateAt(account, at string) (s core.Site, rel string, ok bool) {
	dir, rel, _ := strings.Cut(strings.TrimPrefix(at, "sites/"), "/")
	if !strings.HasPrefix(at, "sites/") || rel == "" {
		return s, "", false
	}
	all, err := cratesOf(account, func(d string) bool { return d == dir })
	if err != nil || len(all) != 1 {
		return s, "", false
	}
	return all[0], rel, true
}

// intoCrate brings back a file or a folder inside the site of a container, also into folders of other users in it.
func (s *Source) intoCrate(ctx context.Context, site *core.Site, from, rel string, dir bool) error {
	pr, pw := io.Pipe()
	defer pr.Close()
	line, read := `mkdir -p -- "$1" && cd -- "$1" && rm -rf -- "$2" && cat > "$2"`, s.file
	args := []string{path.Dir(rel), path.Base(rel)}
	if dir {
		line, read, args = `mkdir -p -- "$1" && cd -- "$1" && `+unpack+"--no-overwrite-dir", s.tar, []string{rel}
	}
	go func() { pw.CloseWithError(read(ctx, "/home/"+from, pw)) }()
	if err := inFolder(ctx, site, append([]string{"/bin/sh", "-c", line, "sh"}, args...), pr); err != nil {
		return err
	}
	return giveBack(ctx, s, "/home/"+from, site, rel)
}
