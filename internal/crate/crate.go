// Package crate starts a program for a site with a container: as the customer, who is root among users of their own. The
// engine writes down what is wanted, and "gockpit crate" makes it true and steps aside. It is there because the usual way
// needs two programs with special rights (newuidmap, newgidmap), which no program of a site may ever use, and because
// Ubuntu lets no other program of a customer have users of its own.
package crate

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"syscall"
)

// Crate is one start.
type Crate struct {
	UID  int `json:"uid"` // the customer, who is root inside
	GID  int `json:"gid"`
	From int `json:"from"` // the first of the numbers that belong to this customer alone; they are the other users inside
	Size int `json:"size"`

	Folder string   `json:"folder"`          // the folder of the site, where the program begins
	Runs   string   `json:"runs,omitempty"`  // the folder of the running state, empty at the start
	Lends  []string `json:"lends,omitempty"` // folders and files below Folder that appear as Shelf/0, Shelf/1 …
	Vars   string   `json:"vars,omitempty"`  // Shelf/env: the variables of the container
	Login  string   `json:"login,omitempty"` // Shelf/login: what a registry wants to see
	Door   int      `json:"door,omitempty"`  // the port on 127.0.0.1: podman ends and the container goes on
	Env    []string `json:"env,omitempty"`   // of the program, not of the container
	Args   []string `json:"args"`
	Clear  []string `json:"clear,omitempty"` // runs first when containers of an earlier start are still written down

	Fleet []Start  `json:"fleet,omitempty"` // several containers, in this order and instead of Args
	Envs  []string `json:"envs,omitempty"`  // Shelf/env0, Shelf/env1 …: the variables of those in the fleet
}

// Start is one of several containers that run together.
type Start struct {
	Args   []string `json:"args"`
	Pid    string   `json:"pid"`    // the file with the number of its conmon
	Signal string   `json:"signal"` // what it wants to end with
}

const (
	Shelf = "/mnt"               // a place in memory only the program that is started sees
	Store = ".home/.cache/crate" // images and layers, below the folder of the site. Backups leave .home/.cache out.
	Temp  = Store + "/unpacking" // counts for the disk of the customer, unlike /var/tmp
	low   = 1 << 20              // below this are the users of the system and of the customers
)

// check is there for mistakes of the engine: nobody else can write what is read here.
func (c Crate) check() error {
	if c.UID < 1000 || c.UID >= low || c.GID < 1000 || c.GID >= low || c.From < low || c.Size < 1 || c.Size > 1<<16 || c.Folder == "" || len(c.Args) == 0 && len(c.Fleet) == 0 {
		return errors.New("crate: these numbers are not of a customer")
	}
	return nil
}

func read(r io.Reader) (c Crate, err error) {
	if err = json.NewDecoder(io.LimitReader(r, 64<<20)).Decode(&c); err == nil {
		err = c.check()
	}
	return c, err
}

// take opens a folder or a file of the site for the container, and makes the folder when it is not there. A link can lead
// to other places of the same site only, and whoever gets the open file gets what was looked at here, whatever takes its
// place meanwhile.
func take(root *os.Root, name string) (f *os.File, dir bool, err error) {
	if _, err := root.Stat(name); errors.Is(err, fs.ErrNotExist) {
		if err := root.MkdirAll(name, 0o755); err != nil {
			return nil, false, err
		}
		// Many programs in containers are not root. Nobody but the site itself gets as far as this folder.
		if err := root.Chmod(name, 0o777); err != nil {
			return nil, false, err
		}
	}
	if f, err = root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0); err != nil {
		return nil, false, err
	}
	st, err := f.Stat()
	if err == nil && !st.IsDir() && !st.Mode().IsRegular() {
		err = errors.New("neither a folder nor a file")
	}
	if err != nil {
		return nil, false, errors.Join(err, f.Close())
	}
	return f, st.IsDir(), nil
}
