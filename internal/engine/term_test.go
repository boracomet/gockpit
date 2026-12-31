package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/wire"
)

func TestWindow(t *testing.T) {
	for in, want := range map[Window]Window{{}: {2, 1}, {-5, -5}: {2, 1}, {80, 24}: {80, 24}, {1 << 40, 1 << 40}: {1000, 500}} {
		if got := in.clean(); got != want {
			t.Errorf("%v becomes %v, want %v", in, got, want)
		}
	}
}

// A terminal has the walls of the website, and what is asked for has to be exactly one place.
func TestTermPlaces(t *testing.T) {
	s := core.Site{ID: 7, Account: "ali", Domain: "ali.example", Kind: core.KindStatic}
	for _, p := range [][]string{sandbox(&s), lockedIn("ali", home("ali"), "/etc/x")} {
		for _, want := range []string{"User=ali", "Slice=" + slice("ali"), "ProtectHome=tmpfs", "ProtectSystem=strict", "PrivateDevices=yes", "NoNewPrivileges=yes", "CapabilityBoundingSet=", "ProtectProc=invisible"} {
			if !slices.Contains(p, want) {
				t.Errorf("no %s in %v", want, p)
			}
		}
	}
	all := []core.Site{{ID: 7, Account: "ali"}, {ID: 8, Account: "veli"}, {ID: 9, Account: "ali"}}
	if got := ofSites(all, "ali"); !strings.Contains(got, siteRun(7)) || !strings.Contains(got, siteLog(9)+"/app.log") || strings.Contains(got, siteRun(8)) || strings.Contains(got, siteLog(8)) {
		t.Errorf("a whole account sees %q", got)
	}
	for _, in := range []Term{{}, {Root: true, Site: 1}, {Root: true, Account: "ali"}, {Site: 1, Account: "ali"}} {
		if err := runTerm(nil, &in); err == nil {
			t.Errorf("%+v opens", in)
		}
	}
	if _, err := termArgs(&Term{Account: "root"}, "x", "/dev/pts/1"); err == nil {
		t.Error("an account that is not ours gets a terminal")
	}
	args, err := termArgs(&Term{Root: true}, "x", "/dev/pts/1")
	if err != nil {
		t.Fatal(err)
	}
	if line := strings.Join(args, " "); strings.Contains(line, "--uid") || !strings.HasSuffix(line, "/bin/bash -l") {
		t.Errorf("root: %s", line)
	}
}

func TestTermCount(t *testing.T) {
	var all terms
	var open []*wire.Stream
	for range mostTerms {
		s := new(wire.Stream)
		if err := all.add(s); err != nil {
			t.Fatal(err)
		}
		open = append(open, s)
	}
	if all.add(new(wire.Stream)) == nil {
		t.Error("one too many")
	}
	all.drop(open[0])
	if err := all.add(open[0]); err != nil {
		t.Error(err)
	}
	for _, s := range open {
		all.drop(s)
	}
	all.end()
	if all.add(new(wire.Stream)) == nil {
		t.Error("a terminal opens while the engine ends")
	}
}
