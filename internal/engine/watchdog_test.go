package engine

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// yard is a server a dog can be let loose on.
type yard struct {
	d        *dog
	now      time.Time
	units    map[string]unitState
	mute     map[string]bool
	busy     bool
	fails    bool
	stuck    bool // hangs again after every start
	restarts []string
	told     []string
	asked    int
}

func newYard(names ...string) *yard {
	y := &yard{now: time.Unix(1_800_000_000, 0), units: map[string]unitState{}, mute: map[string]bool{}}
	for _, n := range names {
		y.units[n] = unitState{Load: "loaded", Active: "active"}
	}
	y.d = &dog{of: map[string]*pulse{}, now: func() time.Time { return y.now },
		ask: func(_ context.Context, n string) error {
			y.asked++
			if n == "silent" {
				return errNoPulse
			}
			if y.mute[n] {
				return errors.New("no answer")
			}
			return nil
		},
		restart: func(_ context.Context, n string) error {
			if y.busy {
				return errBusy
			}
			if y.fails {
				return errors.New("it does not start")
			}
			y.restarts = append(y.restarts, n)
			y.mute[n] = y.stuck
			return nil
		},
		tell: func(n, what string) { y.told = append(y.told, n+" "+what) }}
	return y
}

func (y *yard) wait(d time.Duration) {
	for end := y.now.Add(d); y.now.Before(end); y.now = y.now.Add(dogEvery) {
		y.d.look(context.Background(), y.units)
	}
}

func TestDogRestartsWhatHangs(t *testing.T) {
	y := newYard("nginx", "redis-server")
	y.wait(10 * time.Minute)
	if len(y.restarts)+len(y.told) != 0 {
		t.Fatalf("%v %v", y.restarts, y.told)
	}
	y.mute["nginx"] = true
	y.wait(time.Minute)
	if len(y.restarts) != 0 {
		t.Error("it did not wait")
	}
	y.wait(4 * time.Minute)
	if !slices.Equal(y.restarts, []string{"nginx"}) || !slices.Equal(y.told, []string{"nginx hung"}) {
		t.Errorf("%v %v", y.restarts, y.told)
	}
	y.wait(time.Hour)
	if len(y.restarts) != 1 {
		t.Errorf("restarted %d times", len(y.restarts))
	}
}

func TestDogGivesUp(t *testing.T) {
	y := newYard("nginx")
	y.wait(time.Minute)
	y.mute["nginx"], y.stuck = true, true
	y.wait(50 * time.Minute)
	if len(y.restarts) != dogMost || y.told[len(y.told)-1] != "nginx stays" || len(y.told) != dogMost+1 {
		t.Errorf("%d restarts, told %v", len(y.restarts), y.told)
	}
	y.wait(5 * time.Hour)
	if len(y.told) != dogMost+1 || len(y.restarts) != dogMost {
		t.Errorf("it goes on: %v", y.told)
	}
	// When it answers again, everything begins anew.
	y.mute["nginx"], y.stuck = false, false
	y.wait(10 * time.Minute)
	y.mute["nginx"] = true
	y.wait(10 * time.Minute)
	if len(y.restarts) != dogMost+1 {
		t.Errorf("%d restarts", len(y.restarts))
	}

	y = newYard("nginx")
	y.wait(time.Minute)
	y.mute["nginx"], y.fails = true, true
	y.wait(time.Hour)
	if !slices.Equal(y.told, []string{"nginx stays"}) {
		t.Errorf("%v", y.told)
	}
}

func TestDogLeavesAlone(t *testing.T) {
	// Never answered since it runs: it may be set up in a way the panel does not know.
	y := newYard("nginx", "silent")
	y.mute["nginx"] = true
	y.wait(time.Hour)
	if len(y.restarts)+len(y.told) != 0 {
		t.Errorf("%v %v", y.restarts, y.told)
	}
	// Stopped on purpose, or given up by systemd.
	y = newYard("nginx")
	y.wait(time.Minute)
	y.mute["nginx"] = true
	for _, s := range []string{"inactive", "failed"} {
		y.units["nginx"] = unitState{Load: "loaded", Active: s}
		y.wait(time.Hour)
	}
	if len(y.restarts)+len(y.told) != 0 {
		t.Errorf("%v %v", y.restarts, y.told)
	}
	// Somebody changes the server: wait and do it afterwards.
	y = newYard("nginx")
	y.wait(time.Minute)
	y.mute["nginx"], y.busy = true, true
	y.wait(20 * time.Minute)
	if len(y.restarts)+len(y.told) != 0 {
		t.Errorf("%v %v", y.restarts, y.told)
	}
	y.busy = false
	y.wait(time.Minute)
	if len(y.restarts) != 1 {
		t.Errorf("%v %v", y.restarts, y.told)
	}
}

func TestDogSeesNewStarts(t *testing.T) {
	y := newYard("mariadb")
	y.units["mariadb"] = unitState{Active: "active", Again: 4} // from before the panel started
	y.wait(time.Minute)
	if len(y.told) != 0 {
		t.Errorf("%v", y.told)
	}
	y.units["mariadb"] = unitState{Active: "active", Again: 5}
	y.wait(time.Hour)
	if !slices.Equal(y.told, []string{"mariadb ended"}) || len(y.restarts) != 0 {
		t.Errorf("%v %v", y.told, y.restarts)
	}
}

func TestDogIsQuiet(t *testing.T) {
	y := newYard("postfix")
	y.wait(time.Hour)
	if y.asked > 7 {
		t.Errorf("postfix is asked %d times an hour", y.asked)
	}
}

func TestReadUnits(t *testing.T) {
	const s = `Type=forking
Restart=no
NRestarts=0
Id=nginx.service
LoadState=loaded
ActiveState=active

Type=simple
Restart=always
NRestarts=3
Id=redis-server.service
LoadState=loaded
ActiveState=failed

Id=named.service
LoadState=not-found
ActiveState=inactive
`
	u := readUnits(s, []string{"nginx", "redis-server", "named"})
	if len(u) != 2 || u["nginx"] != (unitState{"loaded", "active", "forking", "no", 0}) || u["redis-server"] != (unitState{"loaded", "failed", "simple", "always", 3}) {
		t.Errorf("%+v", u)
	}
}

func TestAsking(t *testing.T) {
	serve := func(say string, hang bool) question {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				if hang {
					t.Cleanup(func() { _ = c.Close() })
					continue
				}
				_, _ = c.Write([]byte(say))
				_ = c.Close()
			}
		}()
		return question{"tcp", l.Addr().String(), "", []string{"220"}}
	}
	if err := serve("220 mail\r\n", false).asks(t.Context()); err != nil {
		t.Error(err)
	}
	if serve("hello", false).asks(t.Context()) == nil {
		t.Error("any answer will do")
	}
	short, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	if serve("", true).asks(short) == nil {
		t.Error("no answer is an answer")
	}
	if (question{"unix", filepath.Join(t.TempDir(), "x"), "", nil}).asks(t.Context()) == nil {
		t.Error("nobody there is an answer")
	}
}

func TestReadPorts(t *testing.T) {
	const s = `LISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:(("nginx",pid=812,fd=6),("nginx",pid=811,fd=6))
LISTEN 0 4096 [::]:443 [::]:* users:(("caddy",pid=77,fd=4))
LISTEN 0 100 127.0.0.1:25 0.0.0.0:* users:(("master",pid=5,fd=13))
LISTEN 0 100 *:8443 *:*
nonsense
`
	got := readPorts(s)
	if !slices.Equal(got, []listens{{80, "nginx", 812}, {443, "caddy", 77}}) {
		t.Errorf("%+v", got)
	}
}

// What the doctor says beforehand is all it does: nothing without a repair, and what needs a choice only when chosen.
func TestMend(t *testing.T) {
	var done []string
	make := func(id string, alone, fix bool, err error) ail {
		a := ill(id, "bad", serviceWhy("nginx"), serviceWhy("nginx"))
		a.Alone = alone
		if fix {
			a.repair(serviceWhy("nginx"), func(context.Context, func(string)) error { done = append(done, id); return err })
		}
		return a
	}
	all := []ail{make("a", false, true, errors.New("no")), make("b", true, true, nil), make("c", false, false, nil), make("d", false, true, nil)}
	log := []string{}
	err := mend(t.Context(), all, nil, "tr", func(s string) { log = append(log, s) })
	if !slices.Equal(done, []string{"a", "d"}) || err == nil || !strings.Contains(strings.Join(log, "\n"), "O olmadan") {
		t.Errorf("%v %v %v", done, err, log)
	}
	done = nil
	if err := mend(t.Context(), all, []string{"b", "c", "x"}, "en", func(string) {}); err != nil || !slices.Equal(done, []string{"b"}) {
		t.Errorf("%v %v", done, err)
	}
}
