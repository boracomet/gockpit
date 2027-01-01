package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/bridge"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/lockbox"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/wire"
)

// input reads what is not typed at a keyboard, line by line.
var input = bufio.NewReader(os.Stdin)

// askPassword takes a password from the environment, or asks without showing it.
func askPassword(what, env string) (string, error) {
	if v := os.Getenv(env); v != "" {
		return v, nil
	}
	fmt.Fprint(os.Stderr, what+": ")
	if term.IsTerminal(os.Stdin.Fd()) {
		raw, err := term.ReadPassword(os.Stdin.Fd())
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(string(raw)), err
	}
	l, err := input.ReadString('\n')
	if err == io.EOF && l != "" {
		err = nil
	}
	return strings.TrimSpace(l), err
}

// lostServer tells whether "restore" means the panel itself: the word after it is a file, or --from says where it lies.
func lostServer(f flags) bool {
	if f.on("from") {
		return true
	}
	if len(f.args) != 1 {
		return false
	}
	st, err := os.Stat(f.args[0])
	return err == nil && st.Mode().IsRegular()
}

// restorePanel puts the backup of a panel on this server: accounts, settings and keys. The websites follow from their own
// backups, see "restore all".
func restorePanel(ctx context.Context, f flags) error {
	if f.on("help") {
		fmt.Printf("%s restore FILE [--port 8443] [--yes]\n%s restore --from s3|sftp|webdav|local [--endpoint URL] [--bucket B] [--host SERVER:22] [--path FOLDER] [--user U] [--key FILE]\n", brand.Bin, brand.Bin)
		return nil
	}
	if err := ready(ctx); err != nil {
		return err
	}
	there, postgres := panel.Lives(brand.Lib)
	if there && !f.on("yes") {
		return say("There is a panel on this server already. With --yes it is put aside and the one from the backup takes its place.", "Bu sunucuda zaten bir panel var. --yes ile kenara alınır, yerini yedekteki alır.")
	}
	port, err := portOf(f)
	if err != nil {
		return err
	}
	word, err := askPassword(tr("Password of the backup", "Yedeğin parolası"), "PANEL_PASSWORD")
	if err != nil {
		return err
	}
	fresh := brand.Lib + ".new"
	if err := os.RemoveAll(fresh); err != nil {
		return err
	}
	if err := os.Mkdir(fresh, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(fresh)
	fmt.Println(tr("Setting up", "Kuruluyor"), brand.Name, brand.Version)
	var from io.ReadCloser
	if f.on("from") {
		if err := prepare(ctx, port, ""); err != nil {
			return err
		}
		if from, err = fetchPanel(ctx, f, word); err != nil {
			return err
		}
	} else if from, err = os.Open(f.args[0]); err != nil {
		return err
	}
	info, err := panel.ReadPanel(ctx, from, word, fresh)
	if err = errors.Join(err, from.Close()); err != nil {
		return err
	}
	fmt.Printf("  %s %s, %d %s\n", tr("backup of", "yedek tarihi:"), when(info.Made), info.Accounts, tr("accounts", "hesap"))
	if !f.on("from") {
		if err := prepare(ctx, port, ""); err != nil {
			return err
		}
	}
	unit := brand.Bin + ".service"
	_ = sh(ctx, "systemctl", "stop", unit)
	if _, err := os.Stat(brand.Lib); err == nil {
		aside := brand.Lib + ".old-" + time.Now().Format("20060102-150405")
		if err := os.Rename(brand.Lib, aside); err != nil {
			return err
		}
		if there {
			fmt.Println("  " + tr("The panel that was here lies in", "Buradaki panel şimdi şurada:") + " " + aside)
			if postgres {
				fmt.Println("  " + tr("Its data stays in PostgreSQL as it was. The panel from the backup keeps its data in a file. To use PostgreSQL again:", "Verileri PostgreSQL'de olduğu gibi duruyor. Yedekten gelen panel verilerini bir dosyada tutar. Yeniden PostgreSQL kullanmak için:") + " " + brand.Bin + " database move postgres --replace")
			}
		} else {
			_ = os.RemoveAll(aside)
		}
	}
	if err := errors.Join(os.Rename(fresh, brand.Lib), sh(ctx, "chown", "-R", brand.Bin+":"+brand.Bin, brand.Lib)); err != nil {
		return err
	}
	if err := startPanel(ctx, port); err != nil {
		return err
	}
	fmt.Printf("\n%s\n\n  https://%s:%d\n\n", tr("The panel is back, with its old passwords:", "Panel eski parolalarıyla geri geldi:"), address(), port)
	if info.Door != "" {
		var now engine.VPNState
		if err := wire.Local(engine.Socket).Call(ctx, "vpn.get", struct{}{}, &now, nil); err != nil || now.Door == "" {
			fmt.Println(tr("The panel was behind a VPN. This server has none yet, so everybody can open the sign-in page. Make a new one:", "Panel bir VPN arkasındaydı. Bu sunucuda henüz VPN yok, giriş sayfasını herkes açabilir. Yenisini kurun:"))
			fmt.Printf("\n  %s vpn make\n\n", brand.Bin)
		}
	}
	fmt.Println(tr("Everybody signs in again, and programs need new app passwords.", "Herkes yeniden giriş yapar, programlar yeni uygulama parolası ister."))
	fmt.Println(tr("Now bring the accounts back from their backups:", "Şimdi hesapları yedeklerinden geri getirin:"))
	fmt.Printf("\n  %s restore all --yes\n\n", brand.Bin)
	return nil
}

// fetchPanel gets the newest backup of the panel from the place it was sent to.
func fetchPanel(ctx context.Context, f flags, word string) (io.ReadCloser, error) {
	p, err := f.depot(f.get("from"))
	if err != nil {
		return nil, err
	}
	if p.Kind == "sftp" {
		host, err := bridge.Address(p.Host)
		if err != nil {
			return nil, err
		}
		key, print, err := bridge.HostKey(ctx, host, false)
		if err != nil {
			return nil, err
		}
		fmt.Println("  "+tr("key of that server:", "o sunucunun anahtarı:"), print)
		p.HostKey = key
	}
	c := wire.Local(engine.Socket)
	src := engine.Source{Repo: engine.Repo{Place: p.Place, Name: lockbox.Name(word), Secret: word}}
	var all []engine.Snap
	if err := c.Call(ctx, "vault.list", src.Repo, &all, nil); err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, say("There is no backup of a panel at this place that this password opens.", "Bu yerde bu parolanın açtığı bir panel yedeği yok.")
	}
	src.Snap = all[0].ID
	var ticket string
	if err := c.Call(ctx, "vault.open", map[string]any{"place": src.Place, "name": src.Name, "secret": src.Secret, "snap": src.Snap, "path": "/" + engine.PanelFile}, &ticket, nil); err != nil {
		return nil, err
	}
	r, _, err := c.Get(ctx, "vault.get", url.Values{"ticket": {ticket}})
	return r, err
}

func portOf(f flags) (int, error) {
	p := f.get("port")
	if p == "" {
		return 8443, nil
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 {
		return 0, core.Bad("port", core.T("A port is a number from 1 to 65535.", "Port, 1 ile 65535 arasında bir sayıdır."))
	}
	return n, nil
}

// startPanel writes the service of the panel and waits until it answers.
func startPanel(ctx context.Context, port int) error {
	if err := os.WriteFile("/etc/systemd/system/"+brand.Bin+".service", []byte(panelUnit(port)), 0o644); err != nil {
		return err
	}
	if err := errors.Join(sh(ctx, "systemctl", "daemon-reload"), sh(ctx, "systemctl", "enable", brand.Bin+".service"), sh(ctx, "systemctl", "restart", brand.Bin+".service")); err != nil {
		return err
	}
	return api.New(locale).Wait(ctx, 20*time.Second)
}
