package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/release"
	"github.com/boracomet/gockpit/internal/wire"
)

// update puts a newer program in the place of the running one: the published one, or a file somebody brings along.
func update(ctx context.Context, f flags) error {
	if len(f.args) > 1 {
		return fmt.Errorf("%s update [%s [--sha256 …]] [--look]", brand.Bin, tr("FILE", "DOSYA"))
	}
	if !f.on("look") && os.Geteuid() != 0 {
		return say("Run this as root on a Linux server.", "Bunu bir Linux sunucuda root olarak çalıştırın.")
	}
	if len(f.args) == 1 {
		raw, err := os.ReadFile(f.args[0])
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		if want := f.get("sha256"); want != "" && !strings.EqualFold(want, hex.EncodeToString(sum[:])) {
			return core.Bad("sha256", core.T("The file is not the one this sum belongs to. Nothing was changed.", "Dosya bu özetin ait olduğu dosya değil. Hiçbir şey değiştirilmedi."))
		}
		return replace(ctx, raw, "")
	}
	src, err := release.From()
	if err != nil {
		return err
	}
	r, err := src.Look(ctx)
	if err != nil {
		return err
	}
	if !release.Newer(r.Version, brand.Version) {
		fmt.Printf(tr("%s %s is the newest version.\n", "%s %s en yeni sürüm.\n"), brand.Name, brand.Version)
		return nil
	}
	fmt.Printf("%s %s → %s, %s\n%s\n", brand.Name, brand.Version, r.Version, r.Date, r.Notes.In(locale))
	if f.on("look") {
		return nil
	}
	raw, err := src.Program(ctx, r)
	if err == nil {
		err = replace(ctx, raw, r.Version)
	}
	note(r.Version, err)
	return err
}

// note writes down how it went, for the pages of the program that runs next.
func note(to string, err error) {
	d := engine.SelfDone{At: time.Now().Unix(), From: brand.Version, To: to, OK: err == nil}
	if err != nil {
		d.Text = core.T(err.Error(), err.Error())
		var e *core.Error
		if errors.As(err, &e) {
			d.Text = e.Msg
		}
	}
	raw, err := json.Marshal(d)
	if err == nil {
		err = os.WriteFile(engine.SelfLast, raw, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "▲", err)
	}
}

// replace changes the program. The sites do not notice. When the new one does not answer, the old program and its
// database come back.
func replace(ctx context.Context, raw []byte, want string) error {
	fresh, old := program+".new", program+".old"
	defer os.Remove(fresh)
	if err := os.WriteFile(fresh, raw, 0o755); err != nil {
		return err
	}
	// It has to run here and has to be this product, before anything stops.
	out, err := exec.CommandContext(ctx, fresh, "version").Output()
	version, ok := strings.CutPrefix(strings.TrimSpace(string(out)), brand.Name+" ")
	if err != nil || !ok || want != "" && version != want {
		return errors.New(core.Tf("This file is not %s for this server. Nothing was changed.", "Bu dosya bu sunucuya uygun %s değil. Hiçbir şey değiştirilmedi.", brand.Name).In(locale))
	}
	fmt.Println(brand.Name, brand.Version, "→", version)
	if err := copyFile(program, old); err != nil {
		return err
	}
	units := []string{brand.Bin + "-engine.service"}
	withPanel := false
	if _, err := os.Stat("/etc/systemd/system/" + brand.Bin + ".service"); err == nil {
		withPanel = true
		units = append(units, brand.Bin+".service")
		if err := sh(ctx, "systemctl", "stop", brand.Bin+".service"); err != nil {
			return err
		}
		_, err := stepOf(ctx, old, "keep", "") // does nothing when the panel keeps its data in the file
		if err := errors.Join(err, keepDB(".old")); err != nil {
			return errors.Join(err, sh(ctx, "systemctl", "start", brand.Bin+".service"))
		}
	}
	start := func() error {
		for _, u := range units {
			_ = sh(ctx, "systemctl", "reset-failed", u) // a program that ended again and again would not be started any more
			if err := sh(ctx, "systemctl", "restart", u); err != nil {
				return err
			}
		}
		if withPanel {
			if err := api.New(locale).Wait(ctx, 30*time.Second); err != nil {
				return err
			}
		}
		var err error
		for range 50 {
			var i engine.Info
			if err = wire.Local(engine.Socket).Call(ctx, "sys.info", struct{}{}, &i, nil); err == nil {
				return nil
			}
			time.Sleep(200 * time.Millisecond)
		}
		return err
	}
	if err := os.Rename(fresh, program); err != nil {
		return err
	}
	err = start()
	if err == nil {
		fmt.Println(tr("Done. The websites kept running.", "Tamam. Web siteleri çalışmaya devam etti."))
		return nil
	}
	fmt.Println(tr("The new program does not answer, so the old one comes back.", "Yeni program yanıt vermiyor, eskisi geri geliyor."))
	if withPanel {
		_ = sh(ctx, "systemctl", "stop", brand.Bin+".service")
		_, err := stepOf(ctx, old, "bring", "")
		if err := errors.Join(err, restoreDB(".old")); err != nil {
			return err
		}
	}
	back := copyFile(old, program)
	// systemd counts how often the new one has ended, and would refuse to start the old one.
	_ = sh(ctx, "systemctl", append([]string{"reset-failed"}, units...)...)
	return errors.Join(err, back, start())
}

var dbFiles = []string{"panel.db", "panel.db-wal", "panel.db-shm"}

// keepDB copies the database of the panel while nobody writes to it.
func keepDB(end string) error {
	for _, n := range dbFiles {
		if err := copyDB(filepath.Join(brand.Lib, n), filepath.Join(brand.Lib, n+end)); err != nil {
			return err
		}
	}
	return nil
}

func restoreDB(end string) error {
	for _, n := range dbFiles {
		if err := copyDB(filepath.Join(brand.Lib, n+end), filepath.Join(brand.Lib, n)); err != nil {
			return err
		}
	}
	return nil
}

// copyDB copies a file into the panel's own folder with the same owner. What is not there is taken away at the other end.
func copyDB(from, to string) error {
	if err := os.Remove(to); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	in, err := os.Open(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, sameOwner(in, out), out.Close())
}
