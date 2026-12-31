package auth_test

import (
	"encoding/base64"
	"testing"

	"github.com/boracomet/gockpit/internal/panel"
	"github.com/boracomet/gockpit/internal/stand"
)

// Whatever a device sends, the panel says yes or no and does not fall over. Only what it asked for is ever taken.
func FuzzMade(f *testing.F) {
	q := panel.PasskeyQuestion{Challenge: "cXVlc3Rpb24", Host: "panel.example", User: &panel.PasskeyOwner{ID: "eA"}}
	for _, alg := range []int64{-7, -8, -257} {
		d := stand.Device{Alg: alg, Origin: "https://panel.example:8443"}
		m := d.Make(q)
		raw, _ := base64.RawURLEncoding.DecodeString(m.Object)
		f.Add(raw)
		if k, err := m.Check(q.Challenge, d.Origin, q.Host); err != nil || k.ID != d.ID() {
			f.Fatalf("a good one is refused: %v", err)
		}
	}
	for _, s := range []string{"\xa0", "\xbf\xff", "\x9b\xff\xff\xff\xff\xff\xff\xff\xff", "\xa1\x01", "\x81\x81\x81\x81\x81\x81\x81\x81\x81\x00", "\x5b\x7f\xff\xff\xff\xff\xff\xff\xff\x00", "\xa1\xa0\x00", "\xa2\x01\x01\x01\x01"} {
		f.Add([]byte(s))
	}
	d := stand.Device{Origin: "https://panel.example:8443"}
	good := d.Make(q)
	f.Fuzz(func(t *testing.T, raw []byte) {
		m := good
		m.Object = base64.RawURLEncoding.EncodeToString(raw)
		k, err := m.Check(q.Challenge, d.Origin, q.Host)
		if err == nil && k.ID != good.ID {
			t.Error("another passkey is taken")
		}
	})
}
