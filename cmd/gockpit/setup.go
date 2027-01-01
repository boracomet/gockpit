package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/wire"
)

const program = "/usr/local/bin/" + brand.Bin

const engineUnit = `[Unit]
Description=` + brand.Name + ` engine
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=` + program + ` engine
Restart=always
RestartSec=2
OOMScoreAdjust=-500
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
`

// The part people reach over the internet runs as a user of its own and can write only into its two folders.
func panelUnit(port int) string {
	return `[Unit]
Description=` + brand.Name + `
After=network-online.target ` + brand.Bin + `-engine.service postgresql.service
Wants=network-online.target

[Service]
User=` + brand.Bin + `
Group=` + brand.Bin + `
ExecStart=` + program + ` serve --port ` + strconv.Itoa(port) + `
Restart=always
RestartSec=2
StateDirectory=` + brand.Bin + `
StateDirectoryMode=0700
RuntimeDirectory=` + brand.Bin + `-panel
RuntimeDirectoryMode=0700
UMask=0077
LimitNOFILE=65536
AmbientCapabilities=` + map[bool]string{true: "CAP_NET_BIND_SERVICE"}[port < 1024] + `
CapabilityBoundingSet=` + map[bool]string{true: "CAP_NET_BIND_SERVICE"}[port < 1024] + `
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
ProtectProc=invisible
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources

[Install]
WantedBy=multi-user.target
`
}

func sh(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out)
	}
	return nil
}

func ready(ctx context.Context) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return say("Run this as root on a Linux server.", "Bunu bir Linux sunucuda root olarak çalıştırın.")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return say("This server does not run systemd, which is needed.", "Bu sunucuda gerekli olan systemd çalışmıyor.")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	if self != program {
		if err := copyFile(self, program); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(from, to string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	t, err := os.CreateTemp(filepath.Dir(to), ".new-")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	_, err = io.Copy(t, f)
	if err := errors.Join(err, t.Chmod(0o755), t.Close()); err != nil {
		return err
	}
	return os.Rename(t.Name(), to)
}

// startEngine puts the engine on this machine and installs what every server needs.
func startEngine(ctx context.Context) error {
	if err := os.WriteFile("/etc/systemd/system/"+brand.Bin+"-engine.service", []byte(engineUnit), 0o644); err != nil {
		return err
	}
	if err := errors.Join(sh(ctx, "systemctl", "daemon-reload"), sh(ctx, "systemctl", "enable", brand.Bin+"-engine.service"), sh(ctx, "systemctl", "restart", brand.Bin+"-engine.service")); err != nil {
		return err
	}
	c := wire.Local(engine.Socket)
	var err error
	for range 50 {
		var i engine.Info
		if err = c.Call(ctx, "sys.info", struct{}{}, &i, nil); err == nil {
			fmt.Println("  " + i.OS + ", " + i.Arch)
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	return c.Call(ctx, "sys.setup", struct{}{}, nil, func(s string) {
		if strings.HasPrefix(s, "›") {
			fmt.Println("  " + s)
		}
	})
}

// prepare makes the user of the panel and starts the engine with everything a server needs. own is where the panel keeps
// its data, "" for the usual file.
func prepare(ctx context.Context, port int, own string) error {
	if _, err := user.Lookup(brand.Bin); err != nil {
		if err := sh(ctx, "useradd", "--system", "--user-group", "--home-dir", brand.Lib, "--no-create-home", "--shell", "/usr/sbin/nologin", brand.Bin); err != nil {
			return err
		}
	}
	if err := errors.Join(os.MkdirAll(brand.Etc, 0o755), os.WriteFile(engine.PortFile, []byte(strconv.Itoa(port)), 0o644)); err != nil {
		return err
	}
	if own != "" && own != "postgres" { // a wrong address shows before anything else is done
		if err := chooseDatabase(ctx, own); err != nil {
			return err
		}
	}
	if err := startEngine(ctx); err != nil || own != "postgres" {
		return err
	}
	return chooseDatabase(ctx, own) // the engine has just installed it
}

func setup(ctx context.Context, f flags) error {
	if err := ready(ctx); err != nil {
		return err
	}
	port, err := portOf(f)
	if err != nil {
		return err
	}
	fmt.Println(tr("Setting up", "Kuruluyor"), brand.Name, brand.Version)
	if err := prepare(ctx, port, f.get("database")); err != nil {
		return err
	}
	if err := startPanel(ctx, port); err != nil {
		return err
	}
	c := api.New(locale)
	who := panel.NewPerson{Email: f.get("email"), Name: f.get("name"), Account: f.get("account"), Password: core.Password(), Locale: locale}
	if who.Email == "" {
		who.Email = "admin@" + hostname()
	}
	if who.Name == "" {
		who.Name = "Admin"
	}
	if who.Account == "" {
		who.Account = "owner"
		if locale == "tr" {
			who.Account = "yonetici"
		}
	}
	_, err = c.Post(ctx, "/local/first", who)
	first := err == nil
	if err != nil && core.AsError(err).Status != 409 {
		return err
	}
	fmt.Println()
	fmt.Println(tr("Ready. Open this address in your browser:", "Hazır. Tarayıcınızda bu adresi açın:"))
	fmt.Printf("\n  https://%s:%d\n\n", address(), port)
	if first {
		fmt.Printf("  %-10s %s\n  %-10s %s\n\n", tr("E-mail", "E-posta"), who.Email, tr("Password", "Parola"), who.Password)
		fmt.Println(tr("The password is shown only now. The browser warns once, because the panel still uses a certificate of its own.", "Parola yalnızca şimdi gösterilir. Panel henüz kendi sertifikasını kullandığı için tarayıcı bir kez uyarır."))
	}
	return nil
}

func hostname() string {
	h, _ := os.Hostname()
	if h = strings.ToLower(h); strings.Contains(h, ".") {
		return h
	}
	return "example.com"
}

// address is how this machine is reached from outside, as far as it knows itself.
func address() string {
	c, err := net.Dial("udp", "9.9.9.9:53") // sends nothing, it only asks the kernel for the way
	if err != nil {
		return "localhost"
	}
	defer c.Close()
	host, _, _ := net.SplitHostPort(c.LocalAddr().String())
	return host
}

func join(ctx context.Context, f flags) error {
	if len(f.args) != 3 {
		return say("Copy the whole command from the page Servers.", "Komutun tamamını Sunucular sayfasından kopyalayın.")
	}
	if err := ready(ctx); err != nil {
		return err
	}
	port := 8444
	if p, err := strconv.Atoi(f.get("port")); err == nil {
		port = p
	}
	if err := engine.Join(ctx, f.args[0], f.args[2], f.args[1], f.get("address"), port); err != nil {
		return err
	}
	fmt.Println(tr("The panel knows this server. Now its programs are set up.", "Panel bu sunucuyu tanıyor. Şimdi programları kuruluyor."))
	if err := startEngine(ctx); err != nil {
		return err
	}
	fmt.Println(tr("Done. You can close this window.", "Tamam. Bu pencereyi kapatabilirsiniz."))
	return nil
}

// remove takes the program off a server and leaves the sites, unless --all says otherwise.
func uninstall(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return say("Run this as root on a Linux server.", "Bunu bir Linux sunucuda root olarak çalıştırın.")
	}
	fmt.Println(tr("The panel goes, all websites, databases and mailboxes stay and keep running.", "Panel kalkar; bütün web siteleri, veritabanları ve posta kutuları kalır ve çalışmayı sürdürür."))
	fmt.Println(tr("From then on nobody renews certificates, makes backups or updates the programs. Certificates run out after at most 90 days.", "Bundan sonra sertifikaları yenileyen, yedek alan ve programları güncelleyen kimse kalmaz. Sertifikaların süresi en geç 90 günde dolar."))
	fmt.Print(tr("Type the word yes to go on: ", "Devam etmek için evet yazın: "))
	var answer string
	_, _ = fmt.Scanln(&answer)
	if !slices.Contains([]string{"yes", "evet", "ja", "si", "sí"}, strings.ToLower(answer)) {
		return nil
	}
	for _, u := range []string{brand.Bin + ".service", brand.Bin + "-engine.service"} {
		_ = sh(ctx, "systemctl", "disable", "--now", u)
		_ = os.Remove("/etc/systemd/system/" + u)
	}
	// The VPN only led to the panel. Its rules and its key go with it, and the next panel begins with an open door.
	gone := engine.EndVPN(ctx)
	fmt.Println(tr("Its data is still in ", "Verileri hâlâ burada: ") + brand.Lib + ", " + brand.Etc)
	gone = errors.Join(gone, sh(ctx, "systemctl", "daemon-reload"))
	if leftover() {
		fmt.Println(program + tr(" stays, too: websites in containers, letters that websites send, and mailing lists need it.", " da kalır: kapsayıcıdaki siteler, sitelerin gönderdiği e-postalar ve posta listeleri onu kullanır."))
		return gone
	}
	return errors.Join(gone, os.Remove(program))
}

// leftover tells whether something that stays behind still calls the program.
func leftover() bool {
	for _, p := range []string{"/etc/systemd/system/" + brand.Bin + "-*.service", brand.Etc + "/sites/*/php.d/*", "/etc/postfix/master.cf"} {
		files, _ := filepath.Glob(p)
		for _, f := range files {
			if b, err := os.ReadFile(f); err != nil || strings.Contains(string(b), program) {
				return true
			}
		}
	}
	return false
}
