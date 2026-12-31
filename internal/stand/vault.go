package stand

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
)

// vaults keeps backups in memory, so that what is saved can be listed, looked into and deleted. The account "defne" has
// two from the start.
func (e *Engine) vaults() {
	type in struct {
		Name   string
		Place  engine.Place
		Snap   string
		Path   string
		Tags   []string
		IDs    []string
		Parcel json.RawMessage
	}
	var mu sync.Mutex
	now := time.Now().Unix()
	first := func(c string) string { return strings.Repeat(c, 64) }
	snaps := map[string][]engine.Snap{"defne@local": {{ID: first("a"), At: now - 11*3600, Tags: []string{"plan"}, Size: 184 << 20, Added: 2 << 20}, {ID: first("b"), At: now - 35*3600, Tags: []string{"plan"}, Size: 183 << 20, Added: 3 << 20}}}
	parcels := map[string]json.RawMessage{}
	sample, _ := json.Marshal(core.Parcel{Format: 1, Made: now - 11*3600, Account: "defne", IPs: []string{"203.0.113.10"}, Sites: []core.ParcelSite{{Site: core.Site{ID: 1, Account: "defne", Domain: "kahve.example", Kind: core.KindPHP, Dir: "kahve.example", Public: "public", PHP: core.PHP{Version: "8.3"}}, Files: true}},
		Databases: []core.ParcelDB{{Engine: "mariadb", Name: "defne_wp", User: "defne_wp", Site: 1}}, Mail: []core.ParcelMail{{Domain: "kahve.example", Boxes: []core.Mailbox{{Address: "info@kahve.example", Hash: "$6$sample$sample", Quota: 1024}}}},
		Zones: []core.Zone{{Name: "kahve.example", Records: []core.Record{{ID: 1, Name: "@", Type: "A", Value: "203.0.113.10"}}}}})
	do := func(op string, f func(x in) (any, error)) {
		e.On(op, func(raw json.RawMessage) (any, error) {
			var x in
			if err := json.Unmarshal(raw, &x); err != nil {
				return nil, err
			}
			mu.Lock()
			defer mu.Unlock()
			x.Name += "@" + x.Place.Kind + x.Place.Endpoint + x.Place.Host + x.Place.Bucket + x.Place.Path
			return f(x)
		})
	}
	count := 0
	do("vault.save", func(x in) (any, error) {
		count++
		s := engine.Snap{ID: fmt.Sprintf("%x", sha256.Sum256(fmt.Append(nil, x.Name, count))), At: time.Now().Unix(), Tags: x.Tags, Size: 184 << 20, Added: 1 << 20}
		snaps[x.Name] = append([]engine.Snap{s}, snaps[x.Name]...)
		parcels[s.ID+x.Name] = x.Parcel
		return s, nil
	})
	do("vault.list", func(x in) (any, error) { return append([]engine.Snap{}, snaps[x.Name]...), nil })
	do("vault.forget", func(x in) (any, error) {
		snaps[x.Name] = slices.DeleteFunc(snaps[x.Name], func(s engine.Snap) bool { return slices.Contains(x.IDs, s.ID) })
		return nil, nil
	})
	do("vault.erase", func(x in) (any, error) { delete(snaps, x.Name); return nil, nil })
	do("vault.parcel", func(x in) (any, error) {
		if p := parcels[x.Snap+x.Name]; p != nil {
			return p, nil
		}
		return json.RawMessage(sample), nil
	})
	do("vault.look", func(x in) (any, error) {
		return map[string][]engine.Entry{
			"/home":                     {{Name: "sites", Dir: true, At: now - 9e5}, {Name: "logs", Dir: true, At: now - 9e5}},
			"/home/sites":               {{Name: "kahve.example", Dir: true, At: now - 9e4}},
			"/home/sites/kahve.example": {{Name: "wp-content", Dir: true, At: now - 9e4}, {Name: "index.php", Size: 405, At: now - 9e5}, {Name: "wp-config.php", Size: 3120, At: now - 9e5}},
		}[x.Path], nil
	})
	e.Say("vault.open", "sample")
	e.Say("vault.test", map[string]string{})
}
