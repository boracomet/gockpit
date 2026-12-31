package crate

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
)

// Owner says whose a file is, in the numbers inside. Mode is left out for links.
type Owner struct {
	Path string      `json:"p"`
	UID  int         `json:"u"`
	GID  int         `json:"g"`
	Mode fs.FileMode `json:"m,omitempty"`
}

// Owners is the word for a program that gives files back to the users inside after a restore. It runs in a crate, in the
// folder of the site, so it can neither reach other files nor give any to somebody else.
const Owners = "owners"

func giveBack(dir string, in io.Reader) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for d := json.NewDecoder(in); ; {
		var o Owner
		if err := d.Decode(&o); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		err := root.Lchown(o.Path, o.UID, o.GID)
		if err == nil && o.Mode != 0 { // a new owner takes some of the rights away
			err = root.Chmod(o.Path, o.Mode)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
}
