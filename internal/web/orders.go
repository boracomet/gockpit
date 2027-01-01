package web

import (
	"net"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/integrations"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// Orders of a shop, see panel.Order. The modules in the folder integrations and programs of one's own use these through
// the API; people see the same list on a page.

func (s *Server) orders() {
	s.get(staff, "/orders", "orders", func(r *req) (any, error) {
		all, err := r.P.Orders(r.Request.Context(), r.U)
		if err != nil {
			return nil, err
		}
		host, port, err := net.SplitHostPort(s.aiHost(r))
		if err != nil {
			host, port = s.aiHost(r), "443"
		}
		return gin.H{"orders": all, "kits": integrations.Kits, "host": host, "port": port, "trusted": s.trusted(s.aiHost(r)), "pin": "sha256//" + s.keyPin(), "mine": r.U.Via == "" && r.U.By == nil && r.U.Mate == nil}, nil
	})
	s.get(staff, "/orders/choices", "", func(r *req) (any, error) {
		plans, err := r.P.Plans(r.Request.Context(), r.U)
		if err != nil {
			return nil, err
		}
		type named struct {
			Name  string `json:"name"`
			Title string `json:"title"`
		}
		packages, apps, servers := []gin.H{}, []named{}, []string{}
		for _, p := range plans {
			packages = append(packages, gin.H{"id": p.ID, "name": p.Name, "role": p.Role, "disk": p.Limits.Disk, "traffic": p.Limits.Traffic})
		}
		for _, a := range panel.Catalog {
			apps = append(apps, named{a.Name, a.Title})
		}
		if r.U.Role == panel.Admin {
			all, err := r.P.Servers(r.Request.Context())
			if err != nil {
				return nil, err
			}
			for _, x := range all {
				servers = append(servers, x.Name)
			}
		}
		return gin.H{"program": brand.Name, "version": brand.Version, "packages": packages, "apps": apps, "servers": servers, "locales": locales()}, nil
	})
	s.router.GET("/orders/module/:kit", s.in(staff, func(r *req) error {
		k, ok := integrations.Find(r.Param("kit"))
		if !ok {
			return core.ErrNotFound
		}
		r.Header("Content-Type", "application/zip")
		r.Header("Content-Disposition", `attachment; filename="`+brand.Bin+"-"+k.Name+`.zip"`)
		return k.Zip(r.Writer)
	}))
	s.do(staff, "/orders", func(r *req) (*Done, error) {
		var in panel.NewOrder
		if err := r.read(&in); err != nil {
			return nil, err
		}
		d, err := r.P.Order(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		return said("The order is on its way.", "Sipariş hazırlanıyor.").with(d).to("/orders/" + d.Number), nil
	})
	s.do(staff, "/orders/shops", func(r *req) (*Done, error) {
		var in struct {
			Kit string `json:"kit"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		k, ok := integrations.Find(in.Kit)
		if !ok {
			return nil, core.Bad("kit", core.T("Choose your shop.", "Mağazanızı seçin."))
		}
		name := k.Title
		if k.Code {
			name = core.Tf("My shop (%s)", "Mağazam (%s)", k.Title).In(r.U.Locale)
		}
		password, err := r.P.AddShop(r.Request.Context(), r.U, name)
		if err != nil {
			return nil, err
		}
		host, port, err := net.SplitHostPort(s.aiHost(r))
		if err != nil {
			host, port = s.aiHost(r), "443"
		}
		l := r.U.Locale
		return said("Enter this in your shop. The app password is shown only once. It opens orders and nothing else.", "Bunları mağazanıza girin. Uygulama parolası yalnızca bir kez gösterilir. Yalnızca siparişleri açar, başka hiçbir şeyi açmaz.").
			secret(core.T("Address", "Adres").In(l), host, core.T("Port", "Port").In(l), port, core.T("App password", "Uygulama parolası").In(l), password,
				core.T("Fingerprint of the key, only when the panel has no certificate of its own yet", "Anahtarın parmak izi, yalnızca panelin henüz geçerli bir sertifikası yoksa").In(l), "sha256//"+s.keyPin()).to("/orders"), nil
	})
	s.do(staff, "/orders/adopt", func(r *req) (*Done, error) {
		var in struct {
			Order   string `json:"order"`
			Account int64  `json:"account"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The shop can go on with this account now.", "Mağaza artık bu hesapla devam edebilir.").to("/orders"), r.P.AdoptOrder(r.Request.Context(), r.U, in.Order, in.Account)
	})
	s.get(staff, "/orders/:order", "order", func(r *req) (any, error) {
		return r.P.Delivery(r.Request.Context(), r.U, r.Param("order"))
	})
	s.do(staff, "/orders/:order", func(r *req) (*Done, error) {
		var in panel.ChangeOrder
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.EditOrder(r.Request.Context(), r.U, r.Param("order"), in)
	})
	s.do(staff, "/orders/:order/extra", func(r *req) (*Done, error) {
		return said("Saved. It stays when the package changes.", "Kaydedildi. Paket değişse de kalır."), r.P.ExtraOrder(r.Request.Context(), r.U, r.Param("order"), func(l *core.Limits) error { return r.read(l) })
	})
	s.do(staff, "/orders/:order/pause", func(r *req) (*Done, error) {
		var in struct {
			On bool `json:"on"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.PauseOrder(r.Request.Context(), r.U, r.Param("order"), in.On)
		return said("Working on it.", "İşlem sürüyor.").task(id), err
	})
	s.do(staff, "/orders/:order/remove", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.RemoveOrder(r.Request.Context(), r.U, r.Param("order"), in.Confirm)
		return said("The account is being deleted. Its backups stay.", "Hesap siliniyor. Yedekleri kalır.").to("/orders").task(id), err
	})
	s.do(staff, "/orders/:order/link", func(r *req) (*Done, error) {
		var in struct {
			Open string `json:"open"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		to, err := r.P.OrderLink(r.Request.Context(), r.U, r.Param("order"), in.Open)
		if err != nil {
			return nil, err
		}
		return said("This link works once, within two minutes.", "Bu bağlantı iki dakika içinde bir kez çalışır.").with(gin.H{"link": to}), nil
	})
}

var argOrder = need("order", "The number of the order in your shop")

func init() {
	tools = append(tools,
		tool{name: "make_order", about: "Sets up what somebody bought: an account, and with \"domain\" or \"app\" a website and a program in it. The number of the order makes it safe to repeat: the same number answers with the same account, and what failed is tried again. The answer holds everything the customer has to know and a letter for them. state is working while the website is being made; ask show_order or wait for the message \"order\" at an address in Notifications.", role: panel.Reseller, method: act, path: "/orders", args: []arg{argOrder,
			need("email", "E-mail address of the customer. A second order of the same person gets an account of its own, name+short@domain"), need("package", "Name or number of the package, from order_choices"), text("name", "Name of the customer"),
			text("domain", "A website is made for this domain"), yes("www", "Also answer at www."), one("kind", "php when left out", "php", "static", "node", "python"), text("app", "A program to install in it, by its name in order_choices"), text("title", "Title of the website, for \"app\""),
			text("short", "Wish for the short name. The next free one is taken"), text("password", "Password for the panel. One is made when left out"), one("locale", "Language of the panel and of the letter", "en", "tr"), text("server", "Name of the server, for administrators with several"),
			yes("invite", "The panel writes to the customer itself, with a link to choose the password"), text("shop", "Name of your shop, for the list")}},
		tool{name: "show_order", about: "How an order stands (working, ready, failed, paused or gone), what it uses, and what the customer has to know. Passwords are in it for one day.", role: panel.Reseller, method: look, path: "/orders/{order}", args: []arg{argOrder}},
		tool{name: "list_orders", about: "All orders with their state, disk space and traffic in MB. -1 means no limit.", role: panel.Reseller, method: look, path: "/orders", shape: part("orders")},
		tool{name: "order_choices", about: "What an order can choose from: packages, programs, servers and languages. Good for testing the connection, too.", role: panel.Reseller, method: look, path: "/orders/choices"},
		tool{name: "change_order", about: "Changes the package, the password, the address or the name of the account of an order. What is left out stays.", role: panel.Reseller, method: act, path: "/orders/{order}", args: []arg{argOrder, text("package", "Name or number of the package"), text("password", "New password"), text("email", "New e-mail address"), text("name", "New name")}},
		tool{name: "give_order_more", about: "Gives the account of an order more than its package has, for extras somebody bought. It stays when the package changes. What is left out stays; 0 takes it back.", role: panel.Reseller, method: act, path: "/orders/{order}/extra", args: append([]arg{argOrder}, extras()...)},
		tool{name: "pause_order", about: "Switches the account of an order and its websites off, or on again. Saying it twice does no harm.", role: panel.Reseller, method: act, path: "/orders/{order}/pause", danger: true, args: []arg{argOrder, yes("on", "true switches it off, false on again").must()}},
		tool{name: "remove_order", about: "Deletes the account of an order with everything in it. Its backups stay. Saying it twice does no harm.", role: panel.Reseller, method: act, path: "/orders/{order}/remove", danger: true, args: []arg{argOrder, argConfirm("The number of the order")}},
		tool{name: "order_link", about: "A link that signs in to the account of an order once, within two minutes, without a password. For the customer in your shop, or for your staff. Make it when somebody clicks, never beforehand.", role: panel.Reseller, method: act, path: "/orders/{order}/link", args: []arg{argOrder, one("open", "Where it leads: a page of the panel, or app for the administration of the installed program", "panel", "sites", "files", "databases", "mail", "dns", "backups", "apps", "usage", "app")}},
		tool{name: "adopt_order", about: "Gives an account that is there already the number of an order, so that a shop can go on with it. An app password that is only for orders may not do this.", role: panel.Reseller, method: act, path: "/orders/adopt", args: []arg{argOrder, argPerson}},
	)
}

func locales() (out []string) {
	for _, l := range core.Languages {
		out = append(out, l.Code)
	}
	return out
}
