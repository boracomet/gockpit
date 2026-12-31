package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

var loadCommands = []command{
	{"load [--days 30] [--server NAME]", core.T("how busy a server was over the last days", "bir sunucunun son günlerde ne kadar yoğun olduğu"), load},
	{"load warn [--disk 90] [--memory 95] [--cpu off] [--server NAME]", core.T("from how many percent on you get a message", "yüzde kaçtan sonra ileti alacağınız"), loadWarn},
}

type loadView struct {
	Days    int            `json:"days"`
	History engine.History `json:"history"`
	Levels  panel.Levels   `json:"levels"`
	Away    *core.Text     `json:"away,omitempty"`
}

func (c *cmd) load() (at string, v loadView, err error) {
	n, err := c.server()
	if err != nil {
		return "", v, err
	}
	at = "/servers/" + id(n)
	days := 30
	if s := c.get("days"); s != "" {
		if days, err = strconv.Atoi(s); err != nil || days < 1 || days > 400 {
			return at, v, core.Bad("days", core.Tf("Between 1 and %d days.", "1 ile %d gün arasında.", 400))
		}
	}
	return at, v, c.Get(c, at+"/load?days="+strconv.Itoa(days), &v)
}

func load(c *cmd) error {
	_, v, err := c.load()
	if err != nil {
		return err
	}
	if c.on("json") {
		return c.show(v, nil, nil)
	}
	if v.Away != nil {
		return core.Conflict(*v.Away)
	}
	h := v.History
	if len(h.List) == 0 {
		fmt.Println(tr("Nothing is written down yet. Come back in an hour.", "Henüz bir şey kaydedilmedi. Bir saat sonra yeniden bakın."))
		return nil
	}
	end := h.List[len(h.List)-1]
	at := func(n int64) string { return time.Unix(n, 0).Format("2006-01-02 15:04") }
	most := 1.0
	for _, s := range h.List {
		most = max(most, float64(s.In+s.Out))
	}
	line := func(of func(engine.Sample) float64) string { return blocks(h.List, 40, of) }
	disk := size(end.Disk) + " / " + size(end.DiskAll)
	if h.Full > 0 {
		disk += ", " + fmt.Sprintf(tr("full in about %d days if it goes on like this", "böyle giderse yaklaşık %d günde dolar"), h.Full)
	}
	return c.show(nil, nil, [][]string{
		{tr("processor", "işlemci"), line(func(s engine.Sample) float64 { return s.CPU / 100 }), fmt.Sprintf(tr("%.0f %% on average, busiest %s: %.0f %%", "ortalama %%%.0f, en yoğun %s: %%%.0f"), h.CPU, at(h.Most.At), h.Most.Peak)},
		{tr("memory", "bellek"), line(func(s engine.Sample) float64 { return float64(s.Memory) / float64(max(s.MemTotal, 1)) }), fmt.Sprintf(tr("%s of %s on average, fullest %s: %s", "ortalama %s / %s, en dolu %s: %s"), size(h.Memory), size(end.MemTotal), at(h.Tight.At), size(h.Tight.Memory))},
		{tr("disk", "disk"), line(func(s engine.Sample) float64 { return float64(s.Disk) / float64(max(s.DiskAll, 1)) }), disk},
		{tr("traffic", "trafik"), line(func(s engine.Sample) float64 { return float64(s.In+s.Out) / most }), fmt.Sprintf(tr("%s in, %s out", "%s geldi, %s gitti"), size(h.In), size(h.Out))},
	})
}

// blocks draws a line of at most n signs; of gives values from 0 to 1.
func blocks(list []engine.Sample, n int, of func(engine.Sample) float64) string {
	marks := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	n = min(n, len(list))
	for i := range n {
		part := list[i*len(list)/n : (i+1)*len(list)/n]
		sum := 0.0
		for _, s := range part {
			sum += of(s)
		}
		b.WriteRune(marks[min(max(int(sum/float64(len(part))*8), 0), 7)])
	}
	return b.String()
}

func loadWarn(c *cmd) error {
	at, v, err := c.load()
	if err != nil {
		return err
	}
	in, changed := v.Levels, false
	for _, x := range []struct {
		name string
		to   *int
	}{{"disk", &in.Disk}, {"memory", &in.Memory}, {"cpu", &in.CPU}} {
		s := c.get(x.name)
		if s == "" {
			continue
		}
		if changed = true; s == "off" {
			s = "0"
		}
		if *x.to, err = strconv.Atoi(strings.Trim(s, "% ")); err != nil {
			return core.Bad(x.name, core.T("Write a number of percent, or off.", "Yüzde olarak bir sayı ya da off yazın."))
		}
	}
	if changed {
		return c.done(c.Post(c, at+"/levels", in))
	}
	say := func(n int) string {
		if n == 0 {
			return tr("never", "hiçbir zaman")
		}
		return fmt.Sprintf("%d %%", n)
	}
	return c.show(v.Levels, nil, [][]string{{tr("disk", "disk"), say(v.Levels.Disk)}, {tr("memory", "bellek"), say(v.Levels.Memory)}, {tr("processor", "işlemci"), say(v.Levels.CPU)}})
}
