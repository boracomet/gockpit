package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// A customer whose account moved reads what to do and may delete the old copy. While the last changes travel, nothing
// can be changed.
func TestAfterMove(t *testing.T) {
	boss := enter(t, "bora@panel.example")
	var plan int64
	if err := here.Panel.DB.QueryRow(`SELECT id FROM plans WHERE role = 'customer' ORDER BY id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	id := boss.send("/customers", `{"role":"customer","email":"gocmen@kus.example","name":"Kus","account":"gocmen","password":"`+stand.Password+`","plan":`+jsonID(plan)+`}`).Data.ID
	p := enter(t, "gocmen@kus.example")
	set := func(state string) {
		t.Helper()
		if _, err := here.Panel.DB.Exec(`INSERT INTO moves (user, source, target, at, state) VALUES (?1, 1, 1, 0, ?2) ON CONFLICT (user) DO UPDATE SET state = ?2`, id, state); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = here.Panel.DB.Exec(`DELETE FROM moves WHERE user = ?`, id) })

	set("away")
	if code, body := p.get("/account"); code != 200 || !strings.Contains(body, "taşınıyor") {
		t.Errorf("%d: the page does not say that the account is moving", code)
	}
	for _, x := range [][2]string{{"POST", "/account/look"}, {"POST", "/files/mkdir"}, {"PUT", "/files/put?path=sites/a.txt"}} {
		if code := p.json(x[0], x[1], `{"name":"x","path":"sites/x"}`, nil); code != http.StatusConflict {
			t.Errorf("%s %s during the move: %d", x[0], x[1], code)
		}
	}

	set("moved")
	var me struct{ Move panel.Moving }
	p.json("GET", "/account", "", &me)
	if m := me.Move; m.State != "moved" || m.From+m.To != "" || m.Source+m.Target != 0 || m.Lead == nil || len(m.Lead.IPs) == 0 {
		t.Errorf("what the customer sees: %+v", me.Move)
	}
	if code, body := p.get("/account"); code != 200 || !strings.Contains(body, `action="/account/move/clear"`) {
		t.Errorf("%d: there is no way to delete the old copy", code)
	}
	if code, body := boss.get("/customers/" + jsonID(id)); code != 200 || !strings.Contains(body, `/move/clear"`) {
		t.Errorf("%d: the administrator cannot delete the old copy", code)
	}
	if code := p.json("POST", "/customers/"+jsonID(id)+"/move/clear", `{}`, nil); code != http.StatusForbidden {
		t.Errorf("the page of administrators is open: %d", code)
	}
	if code := p.json("POST", "/customers/"+jsonID(id)+"/move", `{"server":1}`, nil); code != http.StatusForbidden {
		t.Errorf("a customer can move: %d", code)
	}
}
