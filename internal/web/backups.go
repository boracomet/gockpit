package web

import (
	"io"
	"slices"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// backups are the pages for saving, looking into and bringing back accounts.
func (s *Server) backups() {
	s.get(anyone, "/backups", "backups", func(r *req) (any, error) {
		ctx := r.Request.Context()
		t, err := r.P.Person(ctx, r.U, r.user())
		if err != nil {
			return nil, err
		}
		v, err := r.P.VaultFor(ctx, r.U, t.ID)
		if err != nil {
			return nil, err
		}
		out := gin.H{"vault": v, "person": t}
		if out["backups"], err = r.P.Snaps(ctx, r.U, &v, 0); err != nil {
			return nil, err
		}
		if out["copies"], err = r.P.Copies(ctx, r.U, &v); err != nil {
			return nil, err
		}
		if out["plan"], err = r.P.PlanOf(ctx, &t); err != nil {
			return nil, err
		}
		if out["places"], err = r.P.Places(ctx, r.U, &v); err != nil {
			return nil, err
		}
		if out["sites"], err = r.P.Sites(ctx, r.U, t.ID); err != nil {
			return nil, err
		}
		if r.U.Staff() && t.ID == r.U.ID {
			out["all"], err = r.P.Vaults(ctx, r.U)
		}
		return out, err
	})
	s.do(anyone, "/backups", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
			Site int64 `json:"site"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.MakeBackup(r.Request.Context(), r.U, in.User, in.Site)
		return said("The backup is being made.", "Yedek alınıyor.").task(id), err
	})
	s.do(anyone, "/backups/plan", func(r *req) (*Done, error) {
		in := struct {
			User     int64  `json:"user"`
			When     string `json:"when"`
			Keep     int    `json:"keep"`
			Standard bool   `json:"standard"`
		}{When: "as it is"}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		ctx := r.Request.Context()
		t, err := r.P.Person(ctx, r.U, in.User)
		if err != nil {
			return nil, err
		}
		now, err := r.P.PlanOf(ctx, &t)
		if err != nil {
			return nil, err
		}
		switch in.When { // programs send only what shall change
		case "as it is":
			in.When = now.When
		case "never":
			in.When = ""
		}
		if in.Keep == 0 {
			in.Keep = now.Keep
		}
		if in.Standard { // who writes other times and forgets the check box wants these times
			in.Standard = in.When == now.When && in.Keep == now.Keep
		}
		return said("Saved.", "Kaydedildi."), r.P.SetPlan(ctx, r.U, in.User, panel.BackupPlan{When: in.When, Keep: in.Keep}, in.Standard)
	})
	s.do(anyone, "/backups/look", func(r *req) (*Done, error) {
		var in struct {
			Vault int64 `json:"vault"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("The list is fresh.", "Liste güncel."), r.P.LookAgain(r.Request.Context(), r.U, in.Vault)
	})

	at := func(r *req) (vault, place int64, id string) {
		return r.num("vault"), r.num("place"), r.Param("snap")
	}
	const one = "/backups/of/:vault/:place/:snap"
	s.get(anyone, one, "backup", func(r *req) (any, error) {
		v, pl, id := at(r)
		return r.P.Look(r.Request.Context(), r.U, v, pl, id, r.Query("path"))
	})
	s.do(anyone, one+"/restore", func(r *req) (*Done, error) {
		var k panel.Pick
		if err := r.read(&k); err != nil {
			return nil, err
		}
		v, pl, id := at(r)
		task, err := r.P.Restore(r.Request.Context(), r.U, v, pl, id, k)
		return said("The backup is coming back.", "Yedek geri yükleniyor.").task(task), err
	})
	s.do(anyone, one+"/remove", func(r *req) (*Done, error) {
		v, pl, id := at(r)
		return said("The backup is gone.", "Yedek silindi."), r.P.RemoveSnap(r.Request.Context(), r.U, v, pl, id)
	})
	s.router.GET(one+"/get", s.in(anyone, func(r *req) error {
		v, pl, id := at(r)
		body, name, err := r.P.Download(r.Request.Context(), r.U, v, pl, id, r.Query("path"))
		if err != nil {
			return err
		}
		return send(r.Context, body, name, "")
	}))
	s.do(staff, "/backups/gone/:vault/erase", func(r *req) (*Done, error) {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.EraseVault(r.Request.Context(), r.U, r.num("vault"), in.Confirm)
		return said("The backups are being deleted.", "Yedekler siliniyor.").task(id), err
	})
	s.get(staff, "/backups/gone/:vault", "backups-gone", func(r *req) (any, error) {
		ctx := r.Request.Context()
		v, err := r.P.Vault(ctx, r.U, r.num("vault"))
		if err != nil {
			return nil, err
		}
		snaps, err := r.P.Snaps(ctx, r.U, &v, 0)
		if err != nil {
			return nil, err
		}
		places, err := r.P.Places(ctx, r.U, &v)
		return gin.H{"vault": v, "backups": snaps, "places": places}, err
	})

	s.get(anyone, "/sites/:id/backups", "site-backups", func(r *req) (any, error) {
		ctx := r.Request.Context()
		x, err := r.P.Site(ctx, r.U, r.id())
		if err != nil {
			return nil, err
		}
		v, err := r.P.VaultFor(ctx, r.U, x.User)
		if err != nil {
			return nil, err
		}
		snaps, err := r.P.Snaps(ctx, r.U, &v, x.ID)
		if err != nil {
			return nil, err
		}
		places, err := r.P.Places(ctx, r.U, &v)
		if err != nil {
			return nil, err
		}
		return s.sitePage(r, "backups", gin.H{"vault": v, "backups": snaps, "places": places})
	})

	s.get(anyone, "/backups/places", "backup-places", func(r *req) (any, error) {
		ctx := r.Request.Context()
		own, others, err := r.P.MyPlaces(ctx, r.U)
		if err != nil {
			return nil, err
		}
		v, err := r.P.VaultFor(ctx, r.U, r.U.ID)
		if err != nil {
			return nil, err
		}
		out := gin.H{"places": own, "others": others, "most": r.U.Limits.Targets}
		if out["copies"], err = r.P.Copies(ctx, r.U, &v); err != nil {
			return nil, err
		}
		if out["below"], err = r.P.Below(ctx, r.U); err != nil || r.U.Role != panel.Admin {
			return out, err
		}
		out["plan"] = r.P.StandardPlan(ctx)
		if out["panel"], err = r.P.PanelBackup(ctx, r.U); err != nil {
			return nil, err
		}
		out["servers"], err = r.P.Servers(ctx)
		return out, err
	})
	s.do(anyone, "/backups/places", func(r *req) (*Done, error) {
		var in panel.Place
		if err := r.read(&in); err != nil {
			return nil, err
		}
		_, print, err := r.P.SavePlace(r.Request.Context(), r.U, in)
		if err != nil {
			return nil, err
		}
		if print != "" {
			return said("It works. A small backup went there and back. The key of that server is "+print+". From now on only this one is trusted.", "Çalışıyor. Küçük bir yedek gidip geri geldi. O sunucunun anahtarı "+print+". Bundan sonra yalnızca ona güvenilir."), nil
		}
		if in.Off || in.ID == 1 {
			return said("Saved.", "Kaydedildi."), nil
		}
		return said("Saved. A small backup went there and back.", "Kaydedildi. Küçük bir yedek gidip geri geldi."), nil
	})
	// Programs send only what shall change.
	s.do(anyone, "/backups/places/:id", func(r *req) (*Done, error) {
		ctx := r.Request.Context()
		own, _, err := r.P.MyPlaces(ctx, r.U)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(own, func(pl panel.Place) bool { return pl.ID == r.id() })
		if i < 0 {
			return nil, core.ErrNotFound
		}
		in := own[i]
		in.With = nil
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.With == nil {
			in.With = own[i].With
		}
		in.ID = own[i].ID
		_, _, err = r.P.SavePlace(ctx, r.U, in)
		return said("Saved.", "Kaydedildi."), err
	})
	s.do(anyone, "/backups/places/:id/test", func(r *req) (*Done, error) {
		return said("It works. A small backup went there and back.", "Çalışıyor. Küçük bir yedek gidip geri geldi."), r.P.TestPlace(r.Request.Context(), r.U, r.id())
	})
	s.do(anyone, "/backups/places/:id/remove", func(r *req) (*Done, error) {
		return said("Taken out. What lies there stays there.", "Çıkarıldı. Oradaki yedekler yerinde duruyor."), r.P.RemovePlace(r.Request.Context(), r.U, r.id())
	})
	s.do(admin, "/backups/standard", func(r *req) (*Done, error) {
		var in panel.BackupPlan
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Saved.", "Kaydedildi."), r.P.SetStandardPlan(r.Request.Context(), r.U, in)
	})
	s.do(admin, "/backups/panel", func(r *req) (*Done, error) {
		id, err := r.P.CopyPanel(r.Request.Context(), r.U)
		return said("The backup is being made.", "Yedek alınıyor.").task(id), err
	})
	s.do(admin, "/backups/panel/password", func(r *req) (*Done, error) {
		word, err := r.P.NewPanelPassword(r.Request.Context(), r.U)
		return said("Write this password down on paper and keep it away from this server. Without it the backups cannot be opened.", "Bu parolayı kâğıda yazın ve bu sunucudan ayrı bir yerde saklayın. O olmadan yedekler açılamaz.").secret(core.T("Password for the panel's backups", "Panel yedeklerinin parolası").In(r.U.Locale), word), err
	})
	s.router.GET("/backups/panel/file", s.in(admin, func(r *req) error {
		// Without a password there is nothing to send, and that has to be said before the download begins.
		b, err := r.P.PanelBackup(r.Request.Context(), r.U)
		if err != nil {
			return err
		}
		if !b.On {
			return core.Conflict(core.T("Make a password for these backups first.", "Önce bu yedekler için bir parola oluşturun."))
		}
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(r.P.WritePanel(r.Request.Context(), pw)) }()
		r.P.Audit(r.Request.Context(), r.U, "backup.download", "panel")
		return send(r.Context, pr, brand.Bin+"-panel-"+time.Now().Format("2006-01-02")+".backup", "")
	}))
	s.do(admin, "/backups/all", func(r *req) (*Done, error) {
		in := struct {
			Server int64 `json:"server"`
		}{1}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.RestoreAll(r.Request.Context(), r.U, in.Server)
		return said("All accounts are coming back.", "Bütün hesaplar geri geliyor.").task(id), err
	})
}
