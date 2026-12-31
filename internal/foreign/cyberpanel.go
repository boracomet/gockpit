package foreign

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

type cyberMeta struct {
	Domain   string `xml:"masterDomain"`
	PHP      string `xml:"phpSelection"`
	User     string `xml:"externalApp"`
	Email    string `xml:"email"`
	Children []struct {
		Domain string `xml:"domain"`
		PHP    string `xml:"phpSelection"`
		Path   string `xml:"path"`
	} `xml:"ChildDomains>domain"`
	Databases []struct {
		Name  string `xml:"dbName"`
		User  string `xml:"dbUser"` // older versions have one user and no list
		Pass  string `xml:"password"`
		Users []struct {
			User string `xml:"dbUser"`
			Pass string `xml:"password"`
		} `xml:"databaseUsers"`
	} `xml:"Databases>database"`
	Aliases []string `xml:"Aliases>alias"`
	Records []struct {
		Type  string `xml:"type"`
		Name  string `xml:"name"`
		Value string `xml:"content"`
		Prio  int    `xml:"priority"`
	} `xml:"dnsrecords>dnsrecord"`
	Boxes []struct {
		Address string `xml:"email"`
		Hash    string `xml:"password"`
	} `xml:"emails>emailAccount"`
}

// readXML is lenient: control characters, which the makers of these files let through, are taken out.
func readXML(b []byte, to any) error {
	d := xml.NewDecoder(bytes.NewReader(bytes.Map(func(c rune) rune {
		if c < 32 && c != '\n' && c != '\t' && c != '\r' || c == 0xFFFE || c == 0xFFFF {
			return -1
		}
		return c
	}, b)))
	d.Strict = false
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	if err := d.Decode(to); err != nil {
		return errBroken.With(err)
	}
	return nil
}

// cyberpanel reads what "Create Backup" of a website makes there: meta.xml, the folder of the website, dumps and mail.
func (r *reader) cyberpanel(top string) error {
	f := &r.f
	f.Kind = "cyberpanel"
	var m cyberMeta
	if err := readXML(r.small(top+"/meta.xml", 16<<20), &m); err != nil {
		return err
	}
	main := r.site(m.Domain, m.PHP)
	if main == nil {
		return errBroken
	}
	f.Name, f.Parcel.Owner.Email = m.User, m.Email
	was := "/home/" + m.Domain
	home := top + "/public_html"
	docs := "public_html"
	if r.exists(top + "/public_html.tar.gz") { // versions of long ago
		if err := errors.Join(r.root.RemoveAll(top+"/whole"), r.left.unpack(r.root, top+"/public_html.tar.gz", top+"/whole/public_html")); err != nil {
			return err
		}
		home = top + "/whole"
	} else if !r.dir(home + "/public_html") { // only the pages, not the whole folder
		if err := errors.Join(r.root.MkdirAll(top+"/whole", 0o755), r.root.Rename(home, top+"/whole/public_html")); err != nil {
			return err
		}
		home = top + "/whole"
	}
	cert := func(s *core.ParcelSite) {
		at := top + "/" + s.Domain
		if err := r.cert(s, r.small(at+".privkey.pem", 1<<20), r.small(at+".fullchain.pem", 1<<20)); err != nil {
			r.log("! " + err.Error())
		}
	}
	webs := []web{{main.ID, docs}}
	cert(main)
	for _, a := range m.Aliases {
		r.alias(r.siteByID(webs[0].id), a)
	}
	for _, c := range m.Children {
		dir, ok := strings.CutPrefix(path.Clean(c.Path), was+"/")
		if !ok {
			dir = c.Domain
		}
		if s := r.site(c.Domain, c.PHP); s != nil {
			webs = append(webs, web{s.ID, dir})
			cert(s)
		}
	}
	if old := top + "/" + path.Base(m.Domain) + ".tar.gz"; r.exists(old) && !r.dir(top+"/vmail") { // the mail, in older versions
		if err := r.left.unpack(r.root, old, top+"/vmail"); err != nil {
			return err
		}
	}
	for _, b := range m.Boxes {
		local, _, _ := strings.Cut(b.Address, "@")
		if err := r.box(b.Address, b.Hash, quota(0), top+"/vmail/"+path.Base(local)); err != nil {
			return err
		}
	}
	recs := []core.Record{}
	for _, x := range m.Records {
		v := x.Value
		if strings.EqualFold(x.Type, "TXT") {
			v = strings.Trim(v, `"`)
		}
		recs = append(recs, core.Record{Name: x.Name, Type: x.Type, Value: v, Prio: x.Prio})
	}
	r.zone(m.Domain, recs)
	for _, d := range m.Databases {
		user, hash := d.User, d.Pass
		if len(d.Users) > 0 {
			user, hash = d.Users[0].User, d.Users[0].Pass
		}
		at := top + "/" + path.Base(d.Name) + ".sql"
		if !r.exists(at) {
			at += ".gz"
		}
		if !r.exists(at) {
			r.note("The database %s is not in the archive.", "%s veritabanı arşivde yok.", d.Name)
			continue
		}
		if err := r.database(d.Name, user, hash, at, 0); err != nil {
			return err
		}
	}
	r.note("CyberPanel does not put scheduled jobs, FTP accounts and forwards into its backups. Add them again.", "CyberPanel zamanlanmış işleri, FTP hesaplarını ve yönlendirmeleri yedeğe koymaz. Yeniden ekleyin.")
	return r.settle(home, []string{was}, webs)
}
