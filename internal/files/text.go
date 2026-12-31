package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"

	"github.com/boracomet/gockpit/internal/core"
)

const MaxEdit = 2 << 20

// Text is a file in the editor.
type Text struct {
	Text    string `json:"text"`
	Size    int64  `json:"size"`
	At      int64  `json:"at"`
	Mark    string `json:"mark"`    // stands for this very content
	Charset string `json:"charset"` // utf-8, utf-8-bom, utf-16le … it is written back the same way
	Lines   string `json:"lines"`   // "" or crlf
}

// Charsets are the ways to write letters that the editor knows. The first ones are tried in this order.
var Charsets = []string{"utf-8", "windows-1254", "iso-8859-9", "windows-1252", "iso-8859-1", "windows-1250", "windows-1251", "windows-1253", "windows-1255", "windows-1256", "koi8-r", "utf-8-bom", "utf-16le", "utf-16be"}

func charset(name string) encoding.Encoding {
	switch name {
	case "windows-1250":
		return charmap.Windows1250
	case "windows-1251":
		return charmap.Windows1251
	case "windows-1252":
		return charmap.Windows1252
	case "windows-1253":
		return charmap.Windows1253
	case "windows-1254":
		return charmap.Windows1254
	case "windows-1255":
		return charmap.Windows1255
	case "windows-1256":
		return charmap.Windows1256
	case "iso-8859-1":
		return charmap.ISO8859_1
	case "iso-8859-9":
		return charmap.ISO8859_9
	case "koi8-r":
		return charmap.KOI8R
	case "utf-16le":
		return unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	case "utf-16be":
		return unicode.UTF16(unicode.BigEndian, unicode.UseBOM)
	}
	return nil
}

var (
	errNoText  = core.Conflict(core.T("This is not a text file.", "Bu bir metin dosyası değil."))
	errLetters = core.Bad("charset", core.T("This text has letters that the character set of the file does not know. Save it as UTF-8.", "Bu metinde dosyanın karakter setinde olmayan harfler var. UTF-8 olarak kaydedin."))
)

const bom = "\ufeff"

// decode turns the bytes of a file into text. want is a character set somebody chose; without one it is guessed.
func decode(raw []byte, want string) (text, set string, err error) {
	switch {
	case want != "":
	case bytes.HasPrefix(raw, []byte(bom)):
		want = "utf-8-bom"
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		want = "utf-16le"
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		want = "utf-16be"
	case bytes.IndexByte(raw, 0) >= 0:
		return "", "", errNoText
	case utf8.Valid(raw):
		return string(raw), "utf-8", nil
	default:
		// A set fits when the file comes out the same after a way there and back.
		for _, c := range Charsets[1:3] {
			if s, _, err := decode(raw, c); err == nil {
				if back, err := encode(s, c); err == nil && bytes.Equal(back, raw) {
					return s, c, nil
				}
			}
		}
		return "", "", errNoText
	}
	if want == "utf-8" || want == "utf-8-bom" {
		if raw = bytes.TrimPrefix(raw, []byte(bom)); !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
			return "", "", errNoText
		}
		return string(raw), want, nil
	}
	e := charset(want)
	if e == nil {
		return "", "", core.Bad("charset", core.T("The editor does not know this character set.", "Düzenleyici bu karakter setini tanımıyor."))
	}
	out, err := e.NewDecoder().Bytes(raw)
	if err != nil || bytes.IndexByte(out, 0) >= 0 {
		return "", "", errNoText
	}
	return string(out), want, nil
}

func encode(text, set string) ([]byte, error) {
	switch set {
	case "", "utf-8":
		return []byte(text), nil
	case "utf-8-bom":
		return []byte(bom + text), nil
	}
	e := charset(set)
	if e == nil {
		return nil, core.Bad("charset", core.T("The editor does not know this character set.", "Düzenleyici bu karakter setini tanımıyor."))
	}
	out, err := e.NewEncoder().Bytes([]byte(text))
	if err != nil {
		return nil, errLetters.With(err)
	}
	return out, nil
}

func markOf(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

func (h *Home) whole(name string, most int64) ([]byte, fs.FileInfo, error) {
	f, st, err := h.open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(raw)) > most {
		err = core.Conflict(core.T("This file is too large for the editor. Download it instead.", "Bu dosya düzenleyici için çok büyük. Bunun yerine indirin."))
	}
	return raw, st, err
}

func (h *Home) read(_ *job, in *In) (any, error) {
	raw, st, err := h.whole(in.Path, MaxEdit)
	if err != nil {
		return nil, err
	}
	t := Text{Size: st.Size(), At: st.ModTime().Unix(), Mark: markOf(raw)}
	if t.Text, t.Charset, err = decode(raw, in.Charset); err != nil {
		return nil, err
	}
	if n := strings.Count(t.Text, "\r\n"); n > 0 && n*2 > strings.Count(t.Text, "\n") {
		t.Lines = "crlf"
	}
	t.Text = strings.ReplaceAll(t.Text, "\r\n", "\n")
	return t, nil
}

func (h *Home) write(j *job, in *In) (any, error) {
	if len(in.Text) > MaxEdit {
		return nil, core.Conflict(core.T("This text is too long.", "Bu metin çok uzun."))
	}
	text := strings.ReplaceAll(in.Text, "\r\n", "\n")
	if in.Lines == "crlf" {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	raw, err := encode(text, in.Charset)
	if err != nil {
		return nil, err
	}
	if in.Check {
		if err := grammar(j, in.Path, raw, in.PHP); err != nil {
			return nil, err
		}
	}
	name, err := h.behind(in.Path)
	if err != nil {
		return nil, err
	}
	old, err := h.root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if in.Mark != "" && in.Mark != "new" {
			return nil, &core.Error{Status: 409, Code: "changed", Msg: core.T("This file was deleted meanwhile.", "Bu dosya bu arada silinmiş.")}
		}
	case err != nil:
		return nil, err
	case !old.Mode().IsRegular():
		return nil, core.Conflict(core.Tf("%s is not a file.", "%s bir dosya değil.", Look(Show(path.Base(name)))))
	case in.Mark == "new":
		return nil, there(name)
	case in.Mark != "":
		if now, _, err := h.whole(name, MaxEdit); err != nil || markOf(now) != in.Mark {
			return nil, &core.Error{Status: 409, Code: "changed", Msg: core.T("Somebody or a program changed this file after you opened it.", "Siz açtıktan sonra biri ya da bir program bu dosyayı değiştirmiş.")}
		}
	}
	if err := j.take(int64(len(raw))); err != nil {
		return nil, err
	}
	f, part, err := fresh(h.root, name)
	if errors.Is(err, fs.ErrPermission) && old != nil { // the file is ours, its folder is not
		f, err = h.root.OpenFile(name, os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			return nil, err
		}
		_, err = f.Write(raw)
		return Text{Size: int64(len(raw)), At: time.Now().Unix(), Mark: markOf(raw), Charset: in.Charset, Lines: in.Lines}, errors.Join(err, f.Close())
	}
	if err != nil {
		return nil, err
	}
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Close()); err == nil {
		_, err = settle(h.root, part, name, "replace")
	}
	if err != nil {
		_ = h.root.Remove(part)
		return nil, err
	}
	return Text{Size: int64(len(raw)), At: time.Now().Unix(), Mark: markOf(raw), Charset: in.Charset, Lines: in.Lines}, nil
}

// behind follows a link to the file itself, so that writing changes that file and the link stays.
func (h *Home) behind(name string) (string, error) {
	for range 8 {
		st, err := h.root.Lstat(name)
		if err != nil || st.Mode().Type() != fs.ModeSymlink {
			return name, nil //nolint:nilerr // whoever opens it gets the same error
		}
		to, err := h.root.Readlink(name)
		if err != nil {
			return "", err
		}
		if name = path.Join(path.Dir(name), to); path.IsAbs(to) || name == ".." || strings.HasPrefix(name, "../") {
			break
		}
	}
	return "", core.Conflict(core.T("This link leads nowhere, or out of your files.", "Bu bağlantı hiçbir yere ya da dosyalarınızın dışına çıkıyor."))
}

var (
	rePHPVersion = regexp.MustCompile(`^[5-9]\.[0-9]{1,2}$`)
	rePHPLine    = regexp.MustCompile(` in (?:Standard input code|-|php://stdin) on line ([0-9]+)`)
)

// grammar looks for mistakes that would stop a website. It only reads the text, it never runs it.
func grammar(ctx context.Context, name string, raw []byte, php string) error {
	wrong := func(line int, why string) error {
		return &core.Error{Status: 422, Code: "grammar", Field: "text", Msg: core.Tf("Line %d has a mistake: %s", "%d. satırda bir hata var: %s", line, Look(why))}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".json":
		var v any
		err := json.Unmarshal(raw, &v)
		var at *json.SyntaxError
		if errors.As(err, &at) {
			return wrong(1+bytes.Count(raw[:min(int(at.Offset), len(raw))], []byte("\n")), at.Error())
		}
	case ".php", ".phtml", ".inc":
		if !bytes.Contains(raw, []byte("<?")) {
			return nil
		}
		bin := tool("php")
		if rePHPVersion.MatchString(php) && tool("php"+php) != "" {
			bin = tool("php" + php)
		}
		if bin == "" {
			return nil
		}
		ctx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		c := exec.CommandContext(ctx, bin, "-n", "-l")
		c.Stdin, c.Env, c.WaitDelay = bytes.NewReader(raw), []string{}, time.Second
		said, err := c.CombinedOutput()
		if err == nil || ctx.Err() != nil {
			return nil
		}
		for l := range strings.Lines(string(said)) {
			if m := rePHPLine.FindStringSubmatchIndex(l); m != nil {
				line, _ := strconv.Atoi(l[m[2]:m[3]])
				_, why, ok := strings.Cut(l[:m[0]], "error: ")
				if !ok {
					why = l[:m[0]]
				}
				return wrong(line, strings.TrimSpace(why))
			}
		}
	}
	return nil
}

// Known tells whether the editor knows a character set.
func Known(set string) bool { return set == "" || slices.Contains(Charsets, set) }
