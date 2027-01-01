package stand

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// containers lets the site of the sample that has a container show what it runs, and a newer version come.
func (e *Engine) containers(state panel.State) {
	now := core.Running{Image: "docker.io/louislam/uptime-kuma:2", Digest: "sha256:" + strings.Repeat("4be1c0f97a", 6) + "77aa", At: time.Now().Unix() - 12*86400, Inside: 3001, Size: 442 << 20, Lost: []string{"/app/data"}}
	made := map[int64]core.Site{}
	e.On("site.apply", func(in json.RawMessage) (any, error) {
		var s core.Site
		if err := json.Unmarshal(in, &s); err != nil {
			return nil, err
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		made[s.ID] = s
		return nil, nil
	})
	e.On("site.state", func(in json.RawMessage) (any, error) {
		var v struct{ ID int64 }
		_ = json.Unmarshal(in, &v)
		e.mu.Lock()
		defer e.mu.Unlock()
		if s := made[v.ID]; s.Kind == core.KindContainer {
			own, is := state, now
			own.Small, is.Image = nil, s.Container.Image
			if len(s.Container.Mounts) > 0 {
				is.Lost = nil
			}
			for i, x := range s.Container.Beside {
				is.Beside = append(is.Beside, core.Running{Name: x.Name, Image: x.Image, Digest: "sha256:" + strings.Repeat("c3d81e5b2"+string(rune('0'+i)), 6) + "20fe", At: now.At, Size: 117 << 20})
			}
			own.Image = &is
			return own, nil
		}
		return state, nil
	})
	e.On("site.image", func(json.RawMessage) (any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if now.Before == "" {
			now.Before = "sha256:" + strings.Repeat("9d02ab63e5", 6) + "11cc"
		}
		now.Digest, now.Before, now.At = now.Before, now.Digest, time.Now().Unix()
		return now, nil
	})
}
