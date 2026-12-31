package engine

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

func TestBlend(t *testing.T) {
	var b blend
	at := int64(1_800_000_000) // the clock begins a stretch here
	for i := range int64(30) {
		if _, ok := b.add(Sample{At: at + i*10, CPU: float64(i), Memory: 100 + i, MemTotal: 1000, Disk: i, DiskAll: 50, In: 2 * i}, 300); ok {
			t.Fatalf("done after %d samples", i)
		}
	}
	s, ok := b.add(Sample{At: at + 300, CPU: 50}, 300)
	if !ok || s.At != at+290 || math.Abs(s.CPU-14.5) > 1e-9 || s.Peak != 29 || s.Memory != 114 || s.Disk != 29 || s.In != 29 || s.MemTotal != 1000 {
		t.Fatalf("%v %+v", ok, s)
	}
	if s := b.mean(); s.CPU != 50 || s.At != at+300 {
		t.Fatalf("the next stretch begins with %+v", s)
	}
}

func TestSampleLine(t *testing.T) {
	s := Sample{At: 1_800_000_000, CPU: 12.5, Peak: 99.9, Load: 0.42, Memory: 3 << 30, MemTotal: 8 << 30, Swap: 7, Disk: 61 << 30, DiskAll: 160 << 30, In: 90_000, Out: 700_000}
	if got, ok := readSample(s.line()); !ok || got != s {
		t.Fatalf("%v %+v", ok, got)
	}
	l := s.line()
	for _, bad := range []string{"", "\n", l[:len(l)-1], l[:20] + "\n", strings.Replace(l, "12.5", "NaN", 1), strings.Replace(l, "12.5", "x", 1), strings.Replace(l, "12.5", "-1", 1), "-" + l, l[:len(l)-1] + ",1\n"} {
		if _, ok := readSample(bad); ok {
			t.Errorf("%q is no sample", bad)
		}
	}
}

// A clock that ran ahead for a moment must not hide what comes after it.
func TestShelfWithWrongClock(t *testing.T) {
	text := ""
	for _, at := range []int64{100, 200, 9000, 300, 300, 250, 400} {
		text += Sample{At: at}.line()
	}
	got := ""
	for _, s := range readShelf(text+"500,1", 150, 1000) {
		got += strconv.FormatInt(s.At, 10) + " "
	}
	if got != "200 250 300 400 " {
		t.Errorf("%s", got)
	}
}

// grow makes days of hourly samples whose disk grows by the same amount every day.
func grow(days int, from, perDay, all int64) (out []Sample) {
	for i := range days * 24 {
		out = append(out, Sample{At: 1_800_000_000 + int64(i)*3600, CPU: 10, Peak: 20, Memory: 1 << 30, MemTotal: 4 << 30, Disk: from + int64(i)*perDay/24, DiskAll: all, In: 1, Out: 2})
	}
	return out
}

func TestDiskIsFullIn(t *testing.T) {
	const gb = 1 << 30
	for _, x := range []struct {
		name     string
		list     []Sample
		from, to int
	}{
		{"one of a hundred every day, thirty in use", grow(30, 0, gb, 100*gb), 65, 75},
		{"it stands still", grow(30, 50*gb, 0, 100*gb), 0, 0},
		{"it shrinks", grow(30, 50*gb, -gb, 100*gb), 0, 0},
		{"too short to know", grow(2, 50*gb, gb, 100*gb), 0, 0},
		{"it takes years", grow(30, 0, gb/20, 100*gb), 0, 0},
		{"nearly there", grow(30, 69*gb, gb, 100*gb), 1, 2},
		{"nothing", nil, 0, 0},
	} {
		if n := full(x.list); n < x.from || n > x.to {
			t.Errorf("%s: %d days, want %d to %d", x.name, n, x.from, x.to)
		}
	}
	// A backup that needs half of the disk for an hour every night changes nothing.
	list := grow(30, 0, gb, 200*gb)
	for i := range list {
		if i%24 == 3 {
			list[i].Disk += 80 * gb
		}
	}
	if n := full(list); n < 160 || n > 175 {
		t.Errorf("with backups at night: %d", n)
	}
	// A larger disk came in between.
	list = grow(30, 0, gb, 100*gb)
	for i := range list[400:] {
		list[400+i].DiskAll = 500 * gb
	}
	if n := full(list); n != 0 {
		t.Errorf("another disk: %d", n)
	}
}

func TestDigest(t *testing.T) {
	if h := digest(nil, 300); h.List == nil || len(h.List) != 0 || h.CPU != 0 {
		t.Errorf("%+v", h)
	}
	list := grow(365, 0, 1<<20, 100<<30)
	list[5000].Peak, list[7000].Memory = 97, 4<<30
	h := digest(list, 3600)
	if len(h.List) > historyPoints || len(h.List) < historyPoints/2 {
		t.Errorf("%d points", len(h.List))
	}
	if h.Most.At != list[5000].At || h.Tight.At != list[7000].At || h.CPU != 10 || h.In != int64(len(list))*3600 || h.Out != 2*h.In {
		t.Errorf("%+v %+v %v %d %d", h.Most, h.Tight, h.CPU, h.In, h.Out)
	}
	found := false
	for _, s := range h.List {
		found = found || s.Peak == 97 // the busiest moment is not lost when neighbours share a point
	}
	if !found || h.List[len(h.List)-1].At != list[len(list)-1].At {
		t.Error("the points do not tell the same")
	}
}

func TestRootByPassword(t *testing.T) {
	yes := map[string]string{"permitrootlogin": "yes", "passwordauthentication": "yes"}
	for _, x := range []struct {
		says   map[string]string
		status string
		want   bool
	}{
		{yes, "root P 2026-11-23 0 99999 7 -1", true},
		{yes, "", true},
		{yes, "root L 2026-11-23 0 99999 7 -1", false},
		{yes, "root NP 2026-11-23 0 99999 7 -1", false},
		{map[string]string{"permitrootlogin": "without-password", "passwordauthentication": "yes"}, "root P x", false},
		{map[string]string{"permitrootlogin": "yes", "passwordauthentication": "no", "kbdinteractiveauthentication": "no"}, "root P x", false},
		{map[string]string{"permitrootlogin": "yes", "passwordauthentication": "no", "kbdinteractiveauthentication": "yes"}, "root P x", true},
	} {
		if got := rootByPassword(x.says, x.status); got != x.want {
			t.Errorf("%v %q: %v", x.says, x.status, got)
		}
	}
}

func TestExposed(t *testing.T) {
	list := []listens{{3306, "mariadbd", 1}, {3306, "mariadbd", 1}, {6379, "redis-server", 2}, {80, "nginx", 3}, {27017, "docker-proxy", 4}}
	names := func(f core.Firewall) string {
		var out []string
		for _, l := range exposed(f, list) {
			out = append(out, l.name)
		}
		return strings.Join(out, " ")
	}
	if got := names(core.Firewall{}); got != "mariadbd redis-server docker-proxy" {
		t.Errorf("without a firewall: %s", got)
	}
	if got := names(core.Firewall{On: true}); got != "docker-proxy" {
		t.Errorf("with a firewall: %s", got)
	}
	if got := names(core.Firewall{On: true, Open: []core.Port{{Number: 3000, To: 4000, Proto: "tcp"}, {Number: 6379, Proto: "udp"}}}); got != "mariadbd docker-proxy" {
		t.Errorf("with a hole: %s", got)
	}
}

func TestReleaseEnds(t *testing.T) {
	debian := "version,codename,series,created,release,eol,eol-lts,eol-elts\n12,Bookworm,bookworm,2021-08-14,2023-06-10,2026-07-11,2028-06-30,2033-06-30\n14,Forky,forky,2025-08-09\n"
	ubuntu := "version,codename,series,created,release,eol,eol-server,eol-esm,eol-legacy\n24.04 LTS,Noble Numbat,noble,2023-10-12,2024-04-25,2029-05-31,2029-05-31,2034-04-25,2036-04-29\n25.10,Questing Quokka,questing,2025-04-17,2025-10-09,2026-07-09\n"
	for _, x := range [][3]string{{debian, "bookworm", "2028-06-30"}, {debian, "forky", ""}, {debian, "sid", ""}, {debian, "", ""}, {"", "bookworm", ""}, {ubuntu, "noble", "2029-05-31"}, {ubuntu, "questing", "2026-07-09"}} {
		got := ""
		if at := releaseEnds(x[0], x[1]); !at.IsZero() {
			got = at.Format(time.DateOnly)
		}
		if got != x[2] {
			t.Errorf("%s: %q, want %q", x[1], got, x[2])
		}
	}
}
