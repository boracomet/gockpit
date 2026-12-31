// Package integrations holds what connects a shop with the panel: modules for billing programs and small libraries for
// programs of one's own. The panel hands each of them out as a zip file.
package integrations

import (
	"archive/zip"
	"embed"
	"io"
	"io/fs"
	"strings"
)

//go:embed whmcs hostbill blesta wisecp fossbilling clientexec php node python golang README.md
var files embed.FS

// Kit is one of them.
type Kit struct {
	Name  string `json:"name"` // of the folder and of the file
	Title string `json:"title"`
	Code  bool   `json:"code"` // a library, not a module
}

var Kits = []Kit{
	{"whmcs", "WHMCS", false}, {"hostbill", "HostBill", false}, {"blesta", "Blesta", false}, {"wisecp", "WISECP", false},
	{"fossbilling", "FOSSBilling", false}, {"clientexec", "Clientexec", false},
	{"php", "PHP", true}, {"node", "Node.js", true}, {"python", "Python", true}, {"golang", "Go", true},
}

func Find(name string) (Kit, bool) {
	for _, k := range Kits {
		if k.Name == name {
			return k, true
		}
	}
	return Kit{}, false
}

// Zip writes the files of one, without its tests.
func (k Kit) Zip(w io.Writer) error {
	z := zip.NewWriter(w)
	err := fs.WalkDir(files, k.Name, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(path, "/test/") {
			return err
		}
		b, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := z.Create(strings.TrimPrefix(path, k.Name+"/"))
		if err == nil {
			_, err = f.Write(b)
		}
		return err
	})
	if err != nil {
		return err
	}
	return z.Close()
}
