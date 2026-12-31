package api

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/boracomet/gockpit/internal/core"
)

// Draft is a file of a website in the hands of an editor of this machine. The editor works on a copy in a folder of its
// own, never in the folder of the customer.
type Draft struct {
	c    *Client
	user int64
	path string
	dir  string
	was  string
	in   struct {
		Path    string `json:"path"`
		Text    string `json:"text"`
		Mark    string `json:"mark"`
		Charset string `json:"charset"`
		Lines   string `json:"lines"`
		Check   bool   `json:"check"`
	}
}

var reEnding = regexp.MustCompile(`^\.[A-Za-z0-9]{1,10}$`)

// Draft fetches the text of a file and puts it aside for an editor.
func (c *Client) Draft(ctx context.Context, user int64, name string) (*Draft, error) {
	d := &Draft{c: c, user: user, path: name}
	q := url.Values{"path": {name}, "user": {strconv.FormatInt(user, 10)}}
	if err := c.Get(ctx, "/files/edit?"+q.Encode(), &d.in); err != nil {
		return nil, err
	}
	d.in.Path, d.was = name, d.in.Text
	var err error
	if d.dir, err = os.MkdirTemp("", "edit-"); err != nil { // only its owner gets in
		return nil, err
	}
	if err := os.WriteFile(d.File(), []byte(d.in.Text), 0o600); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// File has the ending of the real one, because editors choose their colours by it. The rest of its name is the customer's.
func (d *Draft) File() string {
	end := path.Ext(d.path)
	if !reEnding.MatchString(end) {
		end = ".txt"
	}
	return filepath.Join(d.dir, "file"+end)
}

func (d *Draft) Close() { _ = os.RemoveAll(d.dir) }

// Editor is the program this person likes to write with.
func (d *Draft) Editor() (*exec.Cmd, error) {
	for _, e := range []string{os.Getenv("VISUAL"), os.Getenv("EDITOR"), "nano", "vi"} {
		if e == "" {
			continue
		}
		if name, err := exec.LookPath(e); err == nil {
			return exec.Command(name, d.File()), nil
		}
		if e == os.Getenv("VISUAL") || e == os.Getenv("EDITOR") { // "code --wait" is no name of a program
			return exec.Command("/bin/sh", "-c", e+` "$1"`, "sh", d.File()), nil
		}
	}
	return nil, core.Conflict(core.T("There is no editor on this machine. Install nano.", "Bu makinede düzenleyici yok. nano kurun."))
}

// Changed reads what the editor left and tells whether it is something new.
func (d *Draft) Changed() (bool, error) {
	raw, err := os.ReadFile(d.File())
	d.in.Text = string(raw)
	return err == nil && d.in.Text != d.was, err
}

// Save writes it back. Without force it stops at a mistake in the grammar and when somebody else wrote meanwhile.
func (d *Draft) Save(ctx context.Context, force bool) (Done, error) {
	in := d.in
	if in.Check = !force; force {
		in.Mark = ""
	}
	var out Done
	return out, d.c.Do(ctx, http.MethodPost, "/files/write?user="+strconv.FormatInt(d.user, 10), in, &out)
}
