package foreign

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// millionNames is a zip with nothing but a list of a million files. Its own count says something else.
func millionNames() []byte {
	one := make([]byte, 47)
	binary.LittleEndian.PutUint32(one, 0x02014b50)
	binary.LittleEndian.PutUint16(one[28:], 1) // the length of the name
	one[46] = 'a'
	head := []byte("PK\x03\x04" + strings.Repeat("\x00", 300))
	list := bytes.Repeat(one, 1_000_000)
	end := make([]byte, 22)
	binary.LittleEndian.PutUint32(end, 0x06054b50)
	binary.LittleEndian.PutUint16(end[8:], 1_000_000&0xffff)
	binary.LittleEndian.PutUint16(end[10:], 1_000_000&0xffff)
	binary.LittleEndian.PutUint32(end[12:], uint32(len(list)))
	binary.LittleEndian.PutUint32(end[16:], uint32(len(head)))
	return append(append(head, list...), end...)
}

func ask(t *testing.T, dir string, q Question) Answer {
	t.Helper()
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(t.Context(), dir, bytes.NewReader(raw), &out, func(string) {}); err != nil {
		t.Fatal(err)
	}
	body, ok := strings.CutPrefix(out.String(), Ready)
	var a Answer
	if err := json.Unmarshal([]byte(body), &a); err != nil || !ok {
		t.Fatal(ok, err, body)
	}
	return a
}

// The process that reads archives gets everything over its input and answers over its output, also when it fails.
func TestRun(t *testing.T) {
	dir := t.TempDir()
	put := func(name string, body []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := Question{What: "read", Options: Options{Most: 1 << 30, Domain: "a.example"}}

	put(Archive, millionNames())
	if a := ask(t, dir, read); a.Error == nil || a.Error.Msg != ErrHuge.Msg {
		t.Errorf("a zip with a million names: %+v", a.Error)
	}
	put(Archive, []byte("no archive"))
	if a := ask(t, dir, read); a.Error == nil || a.Error.Msg != errUnknown.Msg || a.Error.Status != 422 {
		t.Errorf("no archive: %+v", a.Error)
	}
	put(Archive, pack(t, files2(map[string]string{"index.html": "a"})))
	unnamed := read
	unnamed.Options.Domain = ""
	if a := ask(t, dir, unnamed); a.Error == nil || a.Error.Field != "domain" {
		t.Errorf("without a domain: %+v", a.Error)
	}
	if a := ask(t, dir, read); a.Error != nil || len(a.Found.Parcel.Sites) != 1 || a.Found.Parcel.Databases == nil {
		t.Fatalf("%+v", a)
	}

	// What a try that was cut off left behind is not in the way.
	put("files/meta/databases/mariadb-db.sql", []byte("half"))
	put(Dump, []byte("CREATE TABLE t (a int);\n"))
	if a := ask(t, dir, Question{What: "add", Options: Options{Most: 1 << 20}}); a.Error != nil || len(a.Found.Parcel.Databases) != 1 {
		t.Fatalf("%+v", a)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "files/meta/databases/mariadb-db.sql")); err != nil || !strings.Contains(string(b), "CREATE TABLE") {
		t.Error(string(b), err)
	}
	if a := ask(t, dir, Question{What: "fit", Account: "ali"}); a.Error != nil || a.Found.Parcel.Databases[0].Name != "ali_db" {
		t.Errorf("%+v", a)
	}
	if a := ask(t, dir, Question{What: "rm"}); a.Error == nil || a.Error.Msg != core.ErrServer.Msg {
		t.Errorf("%+v", a.Error)
	}
	if err := Run(t.Context(), dir, strings.NewReader(""), io.Discard, nil); err == nil || errors.Is(err, ErrHuge) {
		t.Error("no question:", err)
	}
}
