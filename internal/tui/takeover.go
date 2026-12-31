package tui

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"path"
	"strings"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/panel"
)

// takeover lists the sites of an nginx or Apache that ran without a panel, and makes the chosen ones here.
func takeover() func(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
	ask := map[string]any{} // where the settings are read from, chosen with n
	return func(ctx context.Context, c *api.Client) ([]string, []row, []action, error) {
		l := c.Locale
		from := func(v map[string]any) func(context.Context, map[string]string) (api.Done, error) {
			return func(ctx context.Context, in map[string]string) (api.Done, error) {
				now := maps.Clone(v)
				for k, x := range in {
					now[k] = strings.TrimSpace(x)
				}
				ask = now
				return api.Done{}, nil
			}
		}
		news := []action{
			{title: core.T("Read the nginx or Apache of this server", "Bu sunucudaki nginx ya da Apache'yi oku"), do: from(map[string]any{"here": true})},
			{title: core.T("Read a folder or an archive", "Bir klasörü ya da arşivi oku"), fields: []field{{key: "path", label: core.T("Folder or archive on this server", "Bu sunucudaki klasör ya da arşiv"), hint: core.Text{EN: "/root/old/nginx", TR: "/root/eski/nginx"}}}, do: from(nil)},
		}
		q := url.Values{}
		for k, v := range ask {
			q.Set(k, fmt.Sprint(v))
		}
		var v struct {
			Old    *core.Old    `json:"old"`
			People []panel.User `json:"people"`
		}
		if err := c.Get(ctx, "/takeover?"+q.Encode(), &v); err != nil {
			ask = map[string]any{} // the next try begins anew
			return nil, []row{{cells: []string{core.T("Not read", "Okunamadı").In(l)}, note: core.AsError(err).Msg.In(l), bad: true}}, news, nil
		}
		if v.Old == nil {
			return nil, nil, news, nil
		}
		who := []option{{"0", core.T("myself", "kendim").In(l)}}
		for _, p := range v.People {
			who = append(who, option{itoa(p.ID), p.Name + " (" + p.Email + ")"})
		}
		take := func(sites []string) func(context.Context, map[string]string) (api.Done, error) {
			return func(ctx context.Context, x map[string]string) (api.Done, error) {
				in := maps.Clone(ask)
				in["sites"], in["files"], in["user"] = sites, x["files"] == "on", number(x["user"])
				return c.Post(ctx, "/takeover", in)
			}
		}
		fields := func(files bool) []field {
			out := []field{{key: "user", label: core.T("For whom", "Kimin için"), options: who}}
			if files {
				out = append(out, field{key: "files", label: core.T("Copy the files too", "Dosyaları da kopyala"), value: "on", options: yesNo(l)})
			}
			return out
		}
		var rows []row
		var all []string
		files := false
		for _, s := range v.Old.Sites {
			state := core.T("complete", "eksiksiz").In(l)
			if n := len(s.Left()); n == 1 {
				state = core.T("one line left out", "1 satır aktarılamaz").In(l)
			} else if n > 1 {
				state = fmt.Sprintf(core.T("%d lines left out", "%d satır aktarılamaz").In(l), n)
			}
			r := row{cells: []string{core.ShowDomain(s.Site.Domain), string(s.Site.Kind), state, path.Base(s.At)}}
			if s.Why != (core.Text{}) {
				r.note, r.bad = s.Why.In(l), true
			} else {
				copied := s.Copy != "" || len(s.Beside) > 0
				all, files = append(all, s.Site.Domain), files || copied
				r.acts = append(r.acts, action{title: core.T("Take it over", "Aktar"), fields: fields(copied), do: take([]string{s.Site.Domain})})
			}
			r.acts = append(r.acts, action{title: core.T("What it would be here", "Burada nasıl olur"), told: true, do: told(oldFacts(s, l))}, action{title: core.T("What is left out or different", "Aktarılamayan ya da farklı olan"), told: true, do: told(oldLines(append(s.Left(), s.Near()...), l))})
			rows = append(rows, r)
		}
		if len(all) > 0 {
			news = append(news, action{title: core.T("Take over all of them", "Hepsini aktar"), fields: fields(files), ask: core.Tf("%d sites are made here. The old ones stay as they are.", "Burada %d site oluşturulur. Eskilerine dokunulmaz.", len(all)), do: take(all)})
		}
		return []string{core.T("site", "site").In(l), core.T("runs on", "tür").In(l), "", core.T("stands in", "yeri").In(l)}, rows, news, nil
	}
}

func number(s string) (n int64) {
	_, _ = fmt.Sscan(s, &n)
	return n
}

// told shows names and values without asking the panel.
func told(pairs [][2]string) func(context.Context, map[string]string) (api.Done, error) {
	return func(context.Context, map[string]string) (d api.Done, err error) {
		for _, p := range pairs {
			d.Show = append(d.Show, struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			}{p[0], p[1]})
		}
		return d, nil
	}
}

func oldFacts(s core.OldSite, l string) (out [][2]string) {
	for _, f := range s.Facts() {
		out = append(out, [2]string{f.Title.In(l), f.Value.In(l)})
	}
	return out
}

func oldLines(in []core.OldLine, l string) (out [][2]string) {
	if len(in) == 0 {
		return [][2]string{{core.T("Nothing", "Yok").In(l), core.T("Everything works here as it did there.", "Her şey oradaki gibi çalışır.").In(l)}}
	}
	for i, x := range in {
		if i == 8 {
			return append(out, [2]string{"…", fmt.Sprintf(core.T("and %d more; “takeover” on the command line shows all", "ve %d tane daha; komut satırındaki “takeover” hepsini gösterir").In(l), len(in)-i)})
		}
		out = append(out, [2]string{fmt.Sprintf("%s:%d %s", x.File, x.At, x.Text), x.Note.In(l)})
	}
	return out
}
