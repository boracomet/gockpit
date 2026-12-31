package panel

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

// The backup of a panel opens with its password only, whole or not at all, and says when that panel stood behind a VPN.
func TestPanelCopy(t *testing.T) {
	p, boss, _, _, _ := open(t)
	word, err := p.NewPanelPassword(t.Context(), boss)
	if err != nil {
		t.Fatal(err)
	}
	p.vpn.Store(&core.VPN{Door: core.DoorAdmins})
	var b bytes.Buffer
	if err := p.WritePanel(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	info, err := ReadPanel(bytes.NewReader(b.Bytes()), word, dir)
	if err != nil || info.Accounts != 4 || info.Door != core.DoorAdmins {
		t.Fatalf("%+v %v", info, err)
	}
	was, _ := os.ReadFile(filepath.Join(p.Dir, "secret.key"))
	if is, err := os.ReadFile(filepath.Join(dir, "secret.key")); err != nil || len(is) == 0 || !bytes.Equal(is, was) {
		t.Errorf("the key is another one: %v", err)
	}
	if _, err := ReadPanel(bytes.NewReader(b.Bytes()), word+"x", t.TempDir()); err == nil {
		t.Error("a wrong password opens it")
	}
	if _, err := ReadPanel(bytes.NewReader(b.Bytes()[:b.Len()-1]), word, t.TempDir()); err == nil {
		t.Error("half a file is taken for a whole one")
	}
}
