package web

import (
	"encoding/base64"
	"encoding/json"
	"html/template"
	"slices"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

// step is one thing to do in a guide. How the guides speak, and some of their sentences, come from Gocker, see NOTICE.
type step struct {
	Title    core.Text `json:"title"`
	Body     core.Text `json:"body"`
	Commands []string  `json:"commands,omitempty"`
	Link     string    `json:"link,omitempty"`
}

type guide struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Icon  string `json:"-"`
	Steps []step `json:"steps"`
}

// Where the apps are. These are the addresses their makers name on wireguard.com/install and tailscale.com/download.
const (
	wgPage   = "https://www.wireguard.com/install/"
	tailPage = "https://tailscale.com/download"
	tailMore = "https://login.tailscale.com/admin/machines"
)

var vpnFile = brand.Bin + ".conf"

// takeStep brings the settings to a device. It is also said in the window that shows them once.
func takeStep(kind string) core.Text {
	switch kind {
	case "iphone":
		return core.T("In the app tap the plus sign, then “Create from QR code”, and point the camera at the code. Give it any name and allow the VPN settings.",
			"Uygulamada artı işaretine, sonra “QR kodundan ekle” (Create from QR code) seçeneğine dokunun ve kamerayı koda tutun. İstediğiniz adı verin ve VPN ayarlarına izin verin.")
	case "android":
		return core.T("In the app tap the plus sign, then “Scan from QR code”, and point the camera at the code. Give it any name.",
			"Uygulamada artı işaretine, sonra “QR kodu okut” (Scan from QR code) seçeneğine dokunun ve kamerayı koda tutun. İstediğiniz adı verin.")
	case "linux":
		return core.Tf("Save the file %s. The first line below moves it from the folder Downloads to its place.", "%s dosyasını kaydedin. Aşağıdaki ilk satır onu Downloads (İndirilenler) klasöründen yerine taşır.", vpnFile)
	}
	return core.Tf("Save the file %s. In the WireGuard window press “Import tunnel(s) from file” and choose it. Allow the VPN settings if you are asked, then delete the saved file.",
		"%s dosyasını kaydedin. WireGuard penceresinde “Tünelleri dosyadan içe aktar” (Import tunnel(s) from file) düğmesine basıp dosyayı seçin. Sorulursa VPN ayarlarına izin verin, sonra kaydedilen dosyayı silin.", vpnFile)
}

var getApp = map[string]step{
	"iphone":  {Body: core.T("Get the free WireGuard app from the App Store.", "Ücretsiz WireGuard uygulamasını App Store'dan yükleyin."), Link: "https://apps.apple.com/app/wireguard/id1441195209"},
	"android": {Body: core.T("Get the free WireGuard app from Google Play.", "Ücretsiz WireGuard uygulamasını Google Play'den yükleyin."), Link: "https://play.google.com/store/apps/details?id=com.wireguard.android"},
	"mac":     {Body: core.T("Get the free WireGuard app from the Mac App Store.", "Ücretsiz WireGuard uygulamasını Mac App Store'dan yükleyin."), Link: "https://apps.apple.com/app/wireguard/id1451685025"},
	"windows": {Body: core.T("Download the Windows installer from the official page and open it.", "Windows kurulum dosyasını resmî sayfadan indirip açın."), Link: wgPage},
	"linux":   {Body: core.T("Open a terminal and run the line. It is for Debian and Ubuntu; the page has the one for other systems.", "Bir terminal açın ve satırı çalıştırın. Debian ve Ubuntu içindir; diğer sistemlerinki sayfada yazar."), Commands: []string{"sudo apt install wireguard"}, Link: wgPage},
}

// deviceGuides tell for every system how it comes in. inner is the address of the panel in the VPN.
func deviceGuides(inner string) []guide {
	out := []guide{}
	for _, k := range []guide{{Name: "iphone", Title: "iPhone, iPad", Icon: "phone"}, {Name: "android", Title: "Android", Icon: "phone"}, {Name: "mac", Title: "Mac", Icon: "laptop"}, {Name: "windows", Title: "Windows", Icon: "laptop"}, {Name: "linux", Title: "Linux", Icon: "terminal"}} {
		get := getApp[k.Name]
		get.Title = core.T("Get WireGuard", "WireGuard'ı yükleyin")
		take := step{Title: core.T("Bring the settings over", "Ayarları aktarın"), Body: takeStep(k.Name)}
		on := step{Title: core.T("Turn it on and open the panel", "Açın ve paneli açın"), Body: core.T("Switch the tunnel on in the WireGuard app, then open this address in the browser. Only the panel goes through it, everything else on the device stays as it is.",
			"WireGuard uygulamasında tüneli açın, sonra tarayıcıda bu adrese gidin. Yalnızca panel tünelden geçer, cihazdaki diğer her şey olduğu gibi kalır."), Link: inner}
		gone := step{Title: core.T("If the device is lost", "Cihaz kaybolursa"), Body: core.T("Remove it in the list above. From that moment its key opens nothing.", "Yukarıdaki listeden çıkarın. O andan sonra anahtarı hiçbir şey açmaz.")}
		switch k.Name {
		case "iphone", "android":
			on.Body = join(on.Body, core.T(" A phone runs only one VPN at a time: this one switches off another VPN, and the other way round.", " Telefon aynı anda tek bir VPN çalıştırır: bu, diğer VPN'i kapatır, o da bunu."))
		case "linux":
			take.Commands = []string{"sudo install -D -m 600 ~/Downloads/" + vpnFile + " /etc/wireguard/" + vpnFile + " && rm ~/Downloads/" + vpnFile}
			on.Body = core.T("The first line switches the tunnel on, the second one off. Then open this address in the browser. Only the panel goes through the tunnel.", "İlk satır tüneli açar, ikincisi kapatır. Sonra tarayıcıda bu adrese gidin. Tünelden yalnızca panel geçer.")
			on.Commands = []string{"sudo wg-quick up " + brand.Bin, "sudo wg-quick down " + brand.Bin}
		}
		k.Steps = []step{get, take, on, gone}
		out = append(out, k)
	}
	return out
}

func join(a, b core.Text) core.Text { return core.Text{EN: a.EN + b.EN, TR: a.TR + b.TR} }

// tailGuide is for people who have Tailscale, or want it. The panel signs nobody up anywhere.
func tailGuide() []step {
	return []step{
		{core.T("Install Tailscale on this server", "Bu sunucuya Tailscale kurun"), core.T("Run these lines on the server as root, over SSH. The last one shows a link: open it and sign in at Tailscale.", "Bu satırları sunucuda root olarak SSH üzerinden çalıştırın. Sonuncusu bir bağlantı gösterir: onu açıp Tailscale'de oturum açın."), []string{"curl -fsSL https://tailscale.com/install.sh | sh", "tailscale up"}, tailPage + "/linux"},
		{core.T("Keep the server signed in", "Sunucunun oturumu açık kalsın"), core.T("Tailscale asks every device to sign in again after 180 days. For a server that means: one day the panel is gone. Find this server on the page, open the menu at the end of its row and choose “Disable Key Expiry”.", "Tailscale her cihazdan 180 gün sonra yeniden giriş ister. Bir sunucu için bu, panele bir gün ulaşılamaması demektir. Sayfada bu sunucuyu bulun, satırının sonundaki menüden “Disable Key Expiry” seçeneğini seçin."), nil, tailMore},
		{core.T("Install it on your devices", "Cihazlarınıza kurun"), core.T("Get Tailscale from its page and sign in with the same account.", "Tailscale'i kendi sayfasından kurun ve aynı hesapla oturum açın."), nil, tailPage},
		{core.T("Choose it here", "Burada seçin"), core.T("Load this page again. Tailscale then stands in the list: choose it and save. Everybody in your Tailscale network counts as coming through the VPN then; they still need a password for the panel.", "Bu sayfayı yeniden açın. Tailscale artık listede durur: seçip kaydedin. Tailscale ağınızdaki herkes o zaman VPN'den gelmiş sayılır; panel için yine parola gerekir."), nil, ""},
	}
}

// vpnPage is what there is to see. It never holds a private key.
type vpnPage struct {
	engine.VPNState
	Now    string  `json:"now"`    // who needs the VPN at this moment
	Left   int64   `json:"left"`   // seconds until a trial ends
	From   string  `json:"from"`   // where the reader comes from
	Inside bool    `json:"inside"` // over the VPN
	Inner  string  `json:"inner"`  // the address of the panel in the VPN
	At     string  `json:"at"`     // where devices look for the server
	Own    string  `json:"own"`    // the same, set by hand
	Git    int     `json:"git"`    // sites whose Git service calls the panel
	Off    string  `json:"off"`    // for an emergency
	Guides []guide `json:"guides"`
	Tail   []step  `json:"tailscale"`
	Mine   bool    `json:"mine"` // whether the reader may change it
}

func (s *Server) vpn() {
	const admin = panel.Admin
	s.get(admin, "/vpn", "vpn", func(r *req) (any, error) {
		ctx := r.Request.Context()
		st, err := r.P.LookVPN(ctx)
		if err != nil {
			return nil, err
		}
		d := vpnPage{VPNState: st, Now: r.P.Door(), Inner: r.P.InnerURL(ctx), At: r.P.VPNAt(ctx, r.Request.Host), Own: r.P.Setting(ctx, "vpn_at"), Git: r.P.GitSites(ctx), Off: brand.Bin + " vpn off", Tail: tailGuide(), Mine: r.U.Via == ""}
		d.Guides = deviceGuides(d.Inner)
		if at := vpnFrom(r.Context); at.IsValid() {
			d.From, d.Inside = at.String(), st.Holds(at)
		}
		if st.Trial != "" {
			d.Left = max(0, st.Until-r.P.Now().Unix())
		}
		return d, nil
	})
	s.do(admin, "/vpn/make", func(r *req) (*Done, error) {
		id, err := r.P.MakeVPN(r.Request.Context(), r.U)
		return said("The VPN is being made.", "VPN kuruluyor.").to("/vpn").task(id), err
	})
	s.do(admin, "/vpn/drop", func(r *req) (*Done, error) {
		return said("The VPN is gone, with all its devices.", "VPN bütün cihazlarıyla birlikte kaldırıldı."), r.P.DropVPN(r.Request.Context(), r.U, vpnFrom(r.Context))
	})
	s.do(admin, "/vpn/devices", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		ctx, l := r.Request.Context(), r.U.Locale
		d, err := r.P.AddDevice(ctx, r.U, in.Name, in.Kind, r.Request.Host)
		if err != nil {
			return nil, err
		}
		done := said("The settings are shown only once and are kept nowhere. Whoever has them comes through the VPN: keep them like a password.", "Ayarlar yalnızca bir kez gösterilir ve hiçbir yerde saklanmaz. Elinde olan VPN'den geçer: parola gibi saklayın.").to("/vpn").with(d)
		app := getApp[in.Kind]
		done.Show = []Secret{{Name: "1. " + app.Body.In(l), Link: app.Link}}
		if len(app.Commands) > 0 {
			done.Show[0].Value = app.Commands[0]
		}
		file := Secret{Name: "2. " + takeStep(in.Kind).In(l), Value: d.File, File: vpnFile}
		if in.Kind == "iphone" || in.Kind == "android" {
			done.Show = append(done.Show, Secret{Name: file.Name, Image: d.QR})
			file.Name = core.T("Or take the file, when you read this on the phone itself.", "Ya da bunu telefonun kendisinde okuyorsanız dosyayı alın.").In(l)
		}
		done.Show = append(done.Show, file)
		if in.Kind == "linux" {
			g := deviceGuides("")[slices.Index(core.DeviceKinds, "linux")]
			done.Show = append(done.Show, Secret{Value: g.Steps[1].Commands[0]}, Secret{Name: "3. " + core.T("Switch the tunnel on.", "Tüneli açın.").In(l), Value: g.Steps[2].Commands[0]})
			done.Show = append(done.Show, Secret{Name: "4. " + core.T("Open the panel through it.", "Paneli onun üzerinden açın.").In(l), Link: r.P.InnerURL(ctx) + "/vpn"})
			return done, nil
		}
		done.Show = append(done.Show, Secret{Name: "3. " + core.T("Switch the tunnel on there, then open the panel through it.", "Orada tüneli açın, sonra paneli onun üzerinden açın.").In(l), Link: r.P.InnerURL(ctx) + "/vpn"})
		return done, nil
	})
	s.do(admin, "/vpn/devices/remove", func(r *req) (*Done, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Removed. Its key opens nothing any more.", "Çıkarıldı. Anahtarı artık hiçbir şey açmaz."), r.P.RemoveDevice(r.Request.Context(), r.U, in.Name, vpnFrom(r.Context))
	})
	s.do(admin, "/vpn/own", func(r *req) (*Done, error) {
		var in struct {
			Face string   `json:"face"`
			Nets []string `json:"nets"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.OwnVPN(r.Request.Context(), r.U, in.Face, in.Nets, vpnFrom(r.Context))
	})
	s.do(admin, "/vpn/at", func(r *req) (*Done, error) {
		var in struct {
			At string `json:"at"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved. Devices added from now on use it.", "Kaydedildi. Bundan sonra eklenen cihazlar bunu kullanır."), r.P.SetVPNAt(r.Request.Context(), r.U, in.At)
	})
	s.do(admin, "/vpn/close", func(r *req) (*Done, error) {
		in := struct {
			Door string `json:"door"`
		}{core.DoorAdmins}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Closed on trial for one minute. Press Keep over the VPN, or the panel opens again by itself.", "Bir dakikalığına denemede kapatıldı. VPN üzerinden “Kalsın” düğmesine basın, yoksa panel kendiliğinden yeniden açılır."), r.P.CloseDoor(r.Request.Context(), r.U, in.Door, vpnFrom(r.Context))
	})
	s.do(admin, "/vpn/keep", func(r *req) (*Done, error) {
		return said("The panel stays closed to the outside.", "Panel dışarıya kapalı kalıyor."), r.P.KeepDoor(r.Request.Context(), r.U, vpnFrom(r.Context))
	})
	s.do(admin, "/vpn/open", func(r *req) (*Done, error) {
		return said("The panel opens from everywhere again.", "Panel yeniden her yerden açılır."), r.P.OpenDoor(r.Request.Context(), r.U)
	})
}

// fileURL lets a browser save a text that is nowhere on the server.
func fileURL(s string) template.URL {
	return template.URL("data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString([]byte(s)))
}

// vpnShort leaves the guides out for programs.
func vpnShort(_ *req, raw []byte, _ map[string]any) (any, error) {
	var m map[string]any
	err := json.Unmarshal(raw, &m)
	delete(m, "guides")
	delete(m, "tailscale")
	return m, err
}
