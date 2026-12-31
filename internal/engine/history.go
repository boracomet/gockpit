package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// How busy the server was in the last weeks and months. Two small files hold it, one line for each stretch of time, so
// nothing of it stays in memory and a restart loses at most five minutes.

type shelf struct {
	name string
	step int64 // seconds one line stands for
	days int64 // how long a line is kept
}

var (
	fives = shelf{"five", 300, 8}
	hours = shelf{"hour", 3600, 400}
)

func (s shelf) path() string { return filepath.Join(brand.Etc, "state", "load", s.name) }

// blend makes one sample of many. Stretches begin where the clock says, so all servers agree about them.
type blend struct {
	n   int64
	sum Sample
}

// add takes one more sample. When it belongs to the next stretch, the finished one comes back.
func (b *blend) add(s Sample, step int64) (done Sample, ok bool) {
	if b.n > 0 && b.sum.At/step != s.At/step {
		done, ok = b.mean(), true
		*b = blend{}
	}
	if b.n++; b.n == 1 {
		b.sum = s
		b.sum.Peak = max(s.Peak, s.CPU)
		return done, ok
	}
	b.sum.CPU += s.CPU
	b.sum.Load += s.Load
	b.sum.Memory += s.Memory
	b.sum.Swap += s.Swap
	b.sum.In += s.In
	b.sum.Out += s.Out
	b.sum.Peak = max(b.sum.Peak, s.Peak, s.CPU)
	b.sum.At, b.sum.MemTotal, b.sum.Disk, b.sum.DiskAll = s.At, s.MemTotal, s.Disk, s.DiskAll
	return done, ok
}

func (b *blend) mean() Sample {
	s, n := b.sum, b.n
	s.CPU, s.Load = s.CPU/float64(n), s.Load/float64(n)
	s.Memory, s.Swap, s.In, s.Out = s.Memory/n, s.Swap/n, s.In/n, s.Out/n
	return s
}

func (s Sample) line() string {
	return fmt.Sprintf("%d,%.1f,%.1f,%.2f,%d,%d,%d,%d,%d,%d,%d\n", s.At, s.CPU, s.Peak, s.Load, s.Memory, s.MemTotal, s.Swap, s.Disk, s.DiskAll, s.In, s.Out)
}

// readSample reads a line. One that was cut off by a power failure is no sample.
func readSample(l string) (s Sample, ok bool) {
	f := strings.Split(strings.TrimSuffix(l, "\n"), ",")
	if len(f) != 11 || !strings.HasSuffix(l, "\n") {
		return s, false
	}
	var bad error
	whole := func(i int) int64 {
		n, err := strconv.ParseInt(f[i], 10, 64)
		if err != nil || n < 0 {
			bad = errors.Join(bad, err, strconv.ErrRange)
		}
		return n
	}
	part := func(i int) float64 {
		n, err := strconv.ParseFloat(f[i], 64)
		if err != nil || !(n >= 0) {
			bad = errors.Join(bad, err, strconv.ErrRange)
		}
		return n
	}
	s = Sample{At: whole(0), CPU: part(1), Peak: part(2), Load: part(3), Memory: whole(4), MemTotal: whole(5), Swap: whole(6), Disk: whole(7), DiskAll: whole(8), In: whole(9), Out: whole(10)}
	return s, bad == nil
}

// read returns what was kept between two times, the oldest first. A clock that was wrong for a while and was set right
// leaves lines out of their order, or some from a future that has not come.
func (s shelf) read(from, to int64) []Sample {
	b, _ := os.ReadFile(s.path())
	return readShelf(string(b), from, to)
}

func readShelf(text string, from, to int64) (out []Sample) {
	order := func(a, b Sample) int { return cmp.Compare(a.At, b.At) }
	for l := range strings.Lines(text) {
		if x, ok := readSample(l); ok && x.At >= from && x.At <= to {
			out = append(out, x)
		}
	}
	if !slices.IsSortedFunc(out, order) {
		slices.SortStableFunc(out, order)
	}
	return slices.CompactFunc(out, func(a, b Sample) bool { return a.At == b.At })
}

// keep writes a sample down, and forgets the old ones when the file has grown by a fifth.
func (s shelf) keep(x Sample) error {
	if err := os.MkdirAll(filepath.Dir(s.path()), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path(), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	line := x.line()
	st, err := f.Stat()
	if err == nil && st.Size() > 0 { // half a line at the end would swallow this one
		b := []byte{0}
		if _, e := f.ReadAt(b, st.Size()-1); e == nil && b[0] != '\n' {
			line = "\n" + line
		}
	}
	if err == nil {
		_, err = f.WriteString(line)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if most := s.days * 86400 / s.step; st.Size() < most*6/5*int64(len(line)) {
		return nil
	}
	var text strings.Builder
	for _, old := range s.read(x.At-s.days*86400, x.At) {
		text.WriteString(old.line())
	}
	_, err = write(s.path(), text.String(), 0o600)
	return err
}

// recall brings the last day back after a restart.
func (m *meters) recall(now int64) {
	day := fives.read(now-86400, now)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.day = day
	for _, s := range day {
		if s.At/hours.step == now/hours.step {
			m.hour.add(s, hours.step)
		}
	}
}

// History is how a server did over a longer time.
type History struct {
	List   []Sample `json:"list"`
	CPU    float64  `json:"cpu"`    // on average, percent
	Memory int64    `json:"memory"` // on average
	Most   Sample   `json:"most"`   // the busiest moment
	Tight  Sample   `json:"tight"`  // when the least memory was left
	In     int64    `json:"in"`     // bytes in all
	Out    int64    `json:"out"`
	Full   int      `json:"full"` // days until the disk is full at the pace of this time. 0 = it does not grow, or it takes years
}

const historyPoints = 400

func (e *Engine) history() {
	add(e, "sys.history", func(_ context.Context, in struct{ Days int64 }, _ func(string)) (any, error) {
		if in.Days < 1 || in.Days > hours.days {
			return nil, core.Bad("days", core.Tf("Between 1 and %d days.", "1 ile %d gün arasında.", hours.days))
		}
		s := hours
		if in.Days < fives.days {
			s = fives
		}
		now := time.Now().Unix()
		return digest(s.read(now-in.Days*86400, now), s.step), nil
	})
}

func digest(all []Sample, step int64) History {
	h := History{List: []Sample{}}
	if len(all) == 0 {
		return h
	}
	left := func(s Sample) float64 { return float64(s.MemTotal-s.Memory) / float64(max(s.MemTotal, 1)) }
	h.Most, h.Tight = all[0], all[0]
	var mem int64
	for _, s := range all {
		h.CPU += s.CPU
		mem += s.Memory >> 10
		h.In += s.In * step
		h.Out += s.Out * step
		if s.Peak > h.Most.Peak {
			h.Most = s
		}
		if left(s) < left(h.Tight) {
			h.Tight = s
		}
	}
	n := int64(len(all))
	h.CPU, h.Memory = h.CPU/float64(n), mem/n<<10
	h.Full = full(all)
	// Neighbours share a point when there are more than a chart can show.
	group := (len(all) + historyPoints - 1) / historyPoints
	for part := range slices.Chunk(all, group) {
		var b blend
		for _, s := range part {
			b.add(s, 1<<62)
		}
		h.List = append(h.List, b.mean())
	}
	return h
}

// full says in how many days the disk is full when it goes on like this. It looks at the middle of the first and of the
// last fifth, so that a backup that came and went does not count.
func full(all []Sample) int {
	n := len(all) / 5
	if n == 0 || all[len(all)-1].At-all[0].At < 3*86400 {
		return 0
	}
	mid := func(l []Sample) (at, disk int64) {
		by := slices.SortedFunc(slices.Values(l), func(a, b Sample) int { return cmp.Compare(a.Disk, b.Disk) })
		return l[len(l)/2].At, by[len(by)/2].Disk
	}
	from, before := mid(all[:n])
	to, after := mid(all[len(all)-n:])
	last := all[len(all)-1]
	if all[0].DiskAll != last.DiskAll || after-before < last.DiskAll/1000 { // another disk, or nothing worth a word
		return 0
	}
	days := float64(last.DiskAll-last.Disk) / float64(after-before) * float64(to-from) / 86400
	if days > 400 {
		return 0
	}
	return max(int(days), 1)
}
