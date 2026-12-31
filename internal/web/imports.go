package web

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// Accounts and websites that come in from another panel.
func (s *Server) imports() {
	s.get(anyone, "/import", "import", func(r *req) (any, error) {
		ctx := r.Request.Context()
		t, err := r.P.Person(ctx, r.U, r.user())
		if err != nil {
			return nil, err
		}
		out := gin.H{"person": t}
		if out["import"], err = r.P.ImportOf(ctx, r.U, t.ID); err != nil {
			return nil, err
		}
		if out["all"], err = r.P.Imports(ctx, r.U); err != nil {
			return nil, err
		}
		if !r.U.Staff() {
			return out, nil
		}
		if out["people"], err = r.P.People(ctx, r.U, ""); err != nil {
			return nil, err
		}
		if t.ID == r.U.ID { // whose it will be can wait until everybody has seen what is in it
			if out["plans"], err = r.P.Plans(ctx, r.U); err != nil {
				return nil, err
			}
			out["post"] = r.P.CanPost(ctx)
			if r.U.Role == panel.Admin {
				out["server"], _ = strconv.ParseInt(r.Query("server"), 10, 64)
				out["servers"], err = r.P.Servers(ctx)
			}
		}
		return out, err
	})
	put := func(path, en, tr string, f func(r *req) (int64, error)) {
		s.router.PUT(path, s.in(anyone, func(r *req) error {
			id, err := f(r)
			if err != nil {
				return err
			}
			r.JSON(http.StatusOK, Done{OK: true, Message: core.T(en, tr).In(r.U.Locale), Task: id})
			return nil
		}))
	}
	put("/import/file", "The archive is here and is being read.", "Arşiv geldi, okunuyor.", func(r *req) (int64, error) {
		server, _ := strconv.ParseInt(r.Query("server"), 10, 64)
		return r.P.ImportUpload(r.Request.Context(), r.U, r.user(), server, r.Query("name"), r.Query("domain"), r.Request.Body)
	})
	put("/import/dump", "The database was added.", "Veritabanı eklendi.", func(r *req) (int64, error) {
		return 0, r.P.ImportDump(r.Request.Context(), r.U, r.user(), r.Request.Body)
	})
	s.do(anyone, "/import/fetch", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
			panel.ImportFrom
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.ImportFetch(r.Request.Context(), r.U, in.User, in.ImportFrom)
		return said("The files are being fetched.", "Dosyalar alınıyor.").task(id), err
	})
	s.do(anyone, "/import/again", func(r *req) (*Done, error) {
		var in struct {
			User   int64  `json:"user"`
			Domain string `json:"domain"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.ImportAgain(r.Request.Context(), r.U, in.User, in.Domain)
		return said("The archive is being read.", "Arşiv okunuyor.").task(id), err
	})
	s.do(anyone, "/import/start", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
			panel.Pick
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		id, err := r.P.ImportStart(r.Request.Context(), r.U, in.User, in.Pick)
		return said("It is coming over.", "Aktarılıyor.").task(id), err
	})
	s.do(staff, "/import/give", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"` // in whose account it lies now
			To   int64 `json:"to"`
			panel.NewPerson
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		if in.Password == "" {
			in.Password = core.Password()
		}
		n, err := r.P.GiveImport(r.Request.Context(), r.U, in.User, in.To, in.NewPerson)
		if err != nil {
			return nil, err
		}
		at := "/import?user=" + strconv.FormatInt(n.ID, 10)
		if in.To != 0 {
			return said("Now it lies in this account. Look once more and take it over.", "Artık bu hesapta. Bir kez daha bakıp aktarın.").with(n).to(at), nil
		}
		if in.Invite {
			return said("The customer is there, and a letter with a link for the password is on its way. Look once more and take everything over.", "Müşteri oluşturuldu, parola bağlantısı olan ileti yola çıktı. Bir kez daha bakıp hepsini aktarın.").with(n).to(at), nil
		}
		l := r.U.Locale
		return said("The customer is there. Send these details to the person, then take everything over.", "Müşteri oluşturuldu. Bu bilgileri kişiye iletin, sonra hepsini aktarın.").
			secret(core.T("Address", "Adres").In(l), "https://"+s.address(r.Context), core.T("E-mail", "E-posta").In(l), n.Email, core.T("Password", "Parola").In(l), in.Password).with(n).to(at), nil
	})
	s.do(anyone, "/import/drop", func(r *req) (*Done, error) {
		var in struct {
			User int64 `json:"user"`
		}
		if err := r.read(&in); err != nil {
			return nil, err
		}
		return said("Done.", "Tamam."), r.P.DropImport(r.Request.Context(), r.U, in.User)
	})
}
