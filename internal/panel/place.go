package panel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/store"
)

// The panel keeps its own data in one SQLite file, or in the PostgreSQL database whose address stands in the file
// "database". Both lie in the folder of the panel, which only the panel and root can read.

const (
	fileDB    = "panel.db"
	filePlace = "database"
	fileUndo  = "database.old"
)

// DataPlace is where the panel in this folder keeps its data: the address of a PostgreSQL database, or "" for the file.
func DataPlace(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, filePlace))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(raw)), err
}

// Lives tells whether there is a panel in a folder, and whether its data is in PostgreSQL. It only looks for the names:
// root asks, and the folder belongs to the panel.
func Lives(dir string) (there, postgres bool) {
	_, file := os.Lstat(filepath.Join(dir, fileDB))
	_, place := os.Lstat(filepath.Join(dir, filePlace))
	return file == nil || place == nil, place == nil
}

func setPlace(dir, name, place string) error {
	path := filepath.Join(dir, name)
	if place == "" && name == filePlace {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.WriteFile(path+".new", []byte(place+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func openAt(ctx context.Context, dir, place string) (*sql.DB, error) {
	if place == "" {
		place = filepath.Join(dir, fileDB)
	}
	return store.Open(ctx, place)
}

// Kept says in words where the panel keeps its own data.
func (p *Panel) Kept() string { return PlaceText(p.dataPlace) }

func PlaceText(place string) string {
	if place == "" {
		return "SQLite"
	}
	return "PostgreSQL, " + store.Shown(place)
}

// CheckPlace opens a database that a panel wants to use. It has to be empty, unless what is there may go.
func CheckPlace(ctx context.Context, dir, place string, replace bool) error {
	db, err := openAt(store.Hurry(ctx), dir, place)
	if err != nil {
		return away(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	if n > 0 && !replace {
		return errUsed
	}
	return nil
}

var errUsed = core.Conflict(core.T("This database already holds a panel. Use an empty one, or add --replace to a move: what is there is kept in a file then.", "Bu veritabanında zaten bir panel var. Boş bir veritabanı kullanın ya da taşırken --replace ekleyin; oradaki veriler bir dosyada saklanır."))

// ChoosePlace sets the database of a panel that was never started.
func ChoosePlace(ctx context.Context, dir, place string) error {
	now, err := DataPlace(dir)
	if err != nil || now == place {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, fileDB)); now != "" || err == nil {
		return core.Conflict(core.T("This panel already has its data somewhere. Move it with: gockpit database move", "Bu panelin verileri zaten bir yerde. Şununla taşıyın: gockpit database move"))
	}
	if err := CheckPlace(ctx, dir, place, false); err != nil {
		return err
	}
	return setPlace(dir, filePlace, place)
}

func away(err error) error {
	return (&core.Error{Status: 422, Code: "database", Msg: core.Tf("The database cannot be used: %v", "Veritabanı kullanılamıyor: %v", err)}).With(err)
}

// Move brings the data of a panel that does not run into another database and lets the panel use that one. Nothing is
// deleted: the return value is the file with the copy that was made first. FinishMove or UndoMove comes afterwards.
func Move(ctx context.Context, dir, to string, replace bool, now time.Time) (copied string, err error) {
	from, err := DataPlace(dir)
	if err != nil {
		return "", err
	}
	if from == to {
		return "", core.Conflict(core.T("The panel already uses this database.", "Panel zaten bu veritabanını kullanıyor."))
	}
	ctx = store.Hurry(ctx)
	old, err := openAt(ctx, dir, from)
	if err != nil {
		return "", away(err)
	}
	defer old.Close()
	free := func(what string) string { // two moves may come within a second
		at := filepath.Join(dir, what+now.Format("20060102-150405"))
		for n, name := 2, at+".db"; ; n++ {
			if _, err := os.Lstat(name); err != nil {
				return name
			}
			name = fmt.Sprintf("%s-%d.db", at, n)
		}
	}
	copied = free("panel-")
	if err := store.Snapshot(ctx, old, copied); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fileDB)
	if to != "" {
		err = moveOver(ctx, old, dir, to, replace, free("replaced-"))
	} else if _, there := os.Lstat(path); there == nil {
		err = core.Conflict(core.Tf("%s is in the way. Move it away first.", "%s yolda duruyor. Önce onu kaldırın.", path))
	} else if err = store.Snapshot(ctx, old, path+".new"); err == nil {
		err = os.Rename(path+".new", path)
	}
	if err == nil {
		if err = setPlace(dir, fileUndo, from); err == nil {
			err = setPlace(dir, filePlace, to)
		}
	}
	return copied, err
}

func moveOver(ctx context.Context, old *sql.DB, dir, to string, replace bool, before string) error {
	next, err := openAt(ctx, dir, to)
	if err != nil {
		return away(err)
	}
	defer next.Close()
	var n int
	if err := next.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	if n > 0 && replace {
		if err := store.Snapshot(ctx, next, before); err != nil {
			return err
		}
	}
	if err := store.Copy(ctx, old, next, replace); errors.Is(err, store.ErrUsed) {
		return errUsed
	} else if err != nil {
		return err
	}
	return nil
}

// FinishMove clears up after the panel has started from its new database. The dated copy stays.
func FinishMove(dir string) error {
	place, err := DataPlace(dir)
	if err != nil {
		return err
	}
	if place != "" {
		for _, end := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(filepath.Join(dir, fileDB+end)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	if err := os.Remove(filepath.Join(dir, fileUndo)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// UndoMove lets the panel use the database again that it had before the last Move.
func UndoMove(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, fileUndo))
	if err != nil {
		return err
	}
	old := strings.TrimSpace(string(raw))
	if old != "" { // the file was new, the database it came from is untouched
		for _, end := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(filepath.Join(dir, fileDB+end)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return errors.Join(setPlace(dir, filePlace, old), os.Remove(filepath.Join(dir, fileUndo)))
}

const fileAside = "update.old.db"

// KeepAside copies the data in PostgreSQL into a file before a new version of the program changes it.
func KeepAside(ctx context.Context, dir string) error {
	place, err := DataPlace(dir)
	if err != nil || place == "" {
		return err
	}
	if err := os.Remove(filepath.Join(dir, fileAside)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	db, err := openAt(store.Hurry(ctx), dir, place)
	if err != nil {
		return away(err)
	}
	defer db.Close()
	return store.Snapshot(ctx, db, filepath.Join(dir, fileAside))
}

// BringBack puts that copy into PostgreSQL again. The tables start from nothing, because a newer version may have
// changed them.
func BringBack(ctx context.Context, dir string) error {
	place, err := DataPlace(dir)
	if err != nil || place == "" {
		return err
	}
	old, err := openAt(ctx, dir, filepath.Join(dir, fileAside))
	if err != nil {
		return err
	}
	defer old.Close()
	if err := store.Clear(store.Hurry(ctx), place); err != nil {
		return away(err)
	}
	db, err := openAt(store.Hurry(ctx), dir, place)
	if err != nil {
		return away(err)
	}
	defer db.Close()
	return store.Copy(ctx, old, db, true)
}

// ownKey refuses a database whose secrets were sealed with another key: the panel could read none of them.
func (p *Panel) ownKey(ctx context.Context) error {
	const scope = "settings:key"
	mark := p.Setting(ctx, "key")
	if mark == "" {
		return p.SetSetting(ctx, "key", p.Box.Seal(scope, "ok"))
	}
	if _, err := p.Box.Open(scope, mark); err != nil {
		return &core.Error{Status: 500, Code: "key_other", Msg: core.Tf("This database belongs to another secret.key than the one in %s. Put the right one there.", "Bu veritabanı, %s klasöründekinden başka bir secret.key dosyasına ait. Doğru dosyayı oraya koyun.", p.Dir)}
	}
	return nil
}
