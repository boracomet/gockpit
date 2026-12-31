// Package cftest is a small stand-in for the API of Cloudflare, for tests and for the preview. It keeps everything in
// memory, answers in the same shapes and refuses what the real one refuses.
package cftest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Token is the one the stand-in knows. Every other word is refused.
const Token = "stand-in-token-0123456789abcdefghij"

type obj = map[string]any

type Zone struct {
	ID, Name, Status string
	Settings         map[string]string
	Records          []obj
	Rules            []obj // nil: nobody made a rule yet
	Balancers        []obj
	Purged           []obj
}

type API struct {
	mu      sync.Mutex
	next    int
	Zones   []*Zone
	Tunnels map[string]obj
	Ingress map[string]any
	Pools   []obj           // nil: the account did not buy load balancing
	Lacks   map[string]bool // rights the token does not have: dns, settings, purge, cache, tunnel, balance
	Calls   []string
}

const Account = "acc0000000000000000000000000001"

// New is an account with one domain for each name.
func New(names ...string) *API {
	a := &API{Tunnels: map[string]obj{}, Ingress: map[string]any{}, Lacks: map[string]bool{}}
	for i, n := range names {
		a.Zones = append(a.Zones, &Zone{ID: fmt.Sprintf("zone%028d", i+1), Name: n, Status: "active", Settings: map[string]string{"ssl": "full", "development_mode": "off", "security_level": "medium", "ssl_automatic_mode": "auto"}})
	}
	return a
}

// Look runs f while nobody else changes anything.
func (a *API) Look(f func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f()
}

func (a *API) id(kind string) string {
	a.next++
	return fmt.Sprintf("%s%026d", kind, a.next)
}

// Record puts a record there that somebody made by hand.
func (a *API) Record(zone, kind, name, content string, proxied bool) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, z := range a.Zones {
		if z.Name == zone {
			r := obj{"id": a.id("rec"), "type": kind, "name": name, "content": content, "proxied": proxied, "ttl": 1, "proxiable": kind == "A" || kind == "AAAA" || kind == "CNAME", "comment": ""}
			z.Records = append(z.Records, r)
			return r["id"].(string)
		}
	}
	return ""
}

// Find are the records of a name, as "TYPE content orange|grey".
func (a *API) Find(name string) (out []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, z := range a.Zones {
		for _, r := range z.Records {
			if r["name"] == name {
				light := "grey"
				if r["proxied"] == true {
					light = "orange"
				}
				out = append(out, fmt.Sprint(r["type"], " ", r["content"], " ", light))
			}
		}
	}
	slices.Sort(out)
	return out
}

type refusal struct {
	status, code int
	text         string
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	a.mu.Lock()
	defer a.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/client/v4")
	a.Calls = append(a.Calls, r.Method+" "+path)
	var in obj
	_ = json.NewDecoder(r.Body).Decode(&in)
	var out any
	info := obj{"page": 1, "total_pages": 1}
	bad := &refusal{403, 10000, "Authentication error"}
	if r.Header.Get("Authorization") == "Bearer "+Token {
		out, bad = a.answer(r, strings.Split(strings.Trim(path, "/"), "/"), in, info)
	}
	if bad != nil {
		w.WriteHeader(bad.status)
		_ = json.NewEncoder(w).Encode(obj{"success": false, "result": nil, "messages": []any{}, "errors": []obj{{"code": bad.code, "message": bad.text}}})
		return
	}
	_ = json.NewEncoder(w).Encode(obj{"success": true, "result": out, "messages": []any{}, "errors": []any{}, "result_info": info})
}

var (
	denied = &refusal{403, 10000, "Authentication error"}
	gone   = &refusal{404, 7003, "Could not route to the object"}
)

func (a *API) may(right string) bool { return !a.Lacks[right] }

func (a *API) answer(r *http.Request, p []string, in, info obj) (any, *refusal) {
	at := func(i int) string {
		if i < len(p) {
			return p[i]
		}
		return ""
	}
	switch {
	case r.URL.Path != "" && strings.Join(p, "/") == "user/tokens/verify":
		return obj{"id": "tok", "status": "active"}, nil
	case at(0) == "zones" && len(p) == 1:
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		per, page = max(per, 5), max(page, 1)
		all := []obj{}
		for _, z := range a.Zones {
			all = append(all, z.show())
		}
		info["page"], info["total_pages"] = page, (len(all)+per-1)/per
		from := min((page-1)*per, len(all))
		return all[from:min(from+per, len(all))], nil
	case at(0) == "zones":
		i := slices.IndexFunc(a.Zones, func(z *Zone) bool { return z.ID == p[1] })
		if i < 0 {
			return nil, gone
		}
		if len(p) == 2 {
			return a.Zones[i].show(), nil
		}
		return a.zone(r, a.Zones[i], p[2:], in)
	case at(0) == "accounts" && at(1) == Account && at(2) == "cfd_tunnel":
		if !a.may("tunnel") {
			return nil, denied
		}
		return a.tunnel(r, p[3:], in)
	case at(0) == "accounts" && at(1) == Account && at(2) == "load_balancers" && at(3) == "pools":
		if !a.may("balance") {
			return nil, denied
		}
		if len(p) == 4 && r.Method == http.MethodGet {
			return append([]obj{}, a.Pools...), nil
		}
		for _, x := range a.Pools {
			if x["id"] == at(4) && r.Method == http.MethodPatch {
				for k, v := range in {
					x[k] = v
				}
				return x, nil
			}
		}
	}
	return nil, gone
}

func (z *Zone) show() obj {
	return obj{"id": z.ID, "name": z.Name, "status": z.Status, "paused": false, "account": obj{"id": Account, "name": "Kahve Ltd"}, "plan": obj{"name": "Free Website"}, "name_servers": []string{"ada.ns.cloudflare.com", "bob.ns.cloudflare.com"}, "permissions": []string{}}
}

func (a *API) zone(r *http.Request, z *Zone, p []string, in obj) (any, *refusal) {
	switch {
	case p[0] == "dns_records":
		if !a.may("dns") {
			return nil, denied
		}
		return a.records(r, z, p[1:], in)
	case p[0] == "settings" && len(p) == 2:
		if !a.may("settings") {
			return nil, denied
		}
		v, ok := z.Settings[p[1]]
		if !ok {
			return nil, &refusal{400, 1006, "Unrecognized zone setting name"}
		}
		if r.Method == http.MethodPatch {
			v = fmt.Sprint(in["value"])
			if p[1] == "ssl" {
				if !slices.Contains([]string{"off", "flexible", "full", "strict"}, v) {
					return nil, &refusal{400, 1007, "Invalid value for zone setting ssl"}
				}
				z.Settings["ssl_automatic_mode"] = "custom"
			}
			z.Settings[p[1]] = v
		}
		return obj{"id": p[1], "value": v, "editable": true}, nil
	case p[0] == "purge_cache" && r.Method == http.MethodPost:
		if !a.may("purge") {
			return nil, denied
		}
		if len(in) != 1 {
			return nil, &refusal{400, 1012, "Request must contain one of purge_everything, files, tags, hosts or prefixes"}
		}
		z.Purged = append(z.Purged, in)
		return obj{"id": z.ID}, nil
	case p[0] == "rulesets":
		if !a.may("cache") {
			return nil, denied
		}
		return a.rules(r, z, p[1:], in)
	case p[0] == "load_balancers":
		if !a.may("balance") {
			return nil, denied
		}
		if len(p) == 1 && r.Method == http.MethodGet {
			return append([]obj{}, z.Balancers...), nil
		}
		for _, x := range z.Balancers {
			if len(p) == 2 && x["id"] == p[1] && r.Method == http.MethodPatch {
				for k, v := range in {
					x[k] = v
				}
				return x, nil
			}
		}
	}
	return nil, gone
}

func (a *API) records(r *http.Request, z *Zone, p []string, in obj) (any, *refusal) {
	check := func(x obj) *refusal {
		kind := fmt.Sprint(x["type"])
		name := fmt.Sprint(x["name"])
		if name != z.Name && !strings.HasSuffix(name, "."+z.Name) {
			return &refusal{400, 9005, "DNS name is invalid."}
		}
		address := kind == "A" || kind == "AAAA" || kind == "CNAME"
		if x["proxied"] == true && !address {
			return &refusal{400, 9004, "This record type cannot be proxied."}
		}
		if address {
			for _, o := range z.Records {
				if o["name"] == name && o["id"] != x["id"] && (o["type"] == "CNAME" || kind == "CNAME" && (o["type"] == "A" || o["type"] == "AAAA")) {
					return &refusal{400, 81053, "An A, AAAA, or CNAME record with that host already exists."}
				}
			}
		}
		x["proxiable"] = address
		return nil
	}
	if len(p) == 0 {
		if r.Method == http.MethodPost {
			for _, o := range z.Records {
				if o["name"] == in["name"] && o["type"] == in["type"] && o["content"] == in["content"] {
					return nil, &refusal{400, 81058, "An identical record already exists."}
				}
			}
			if d, ok := in["data"].(map[string]any); ok {
				in["content"] = fmt.Sprint(d["weight"], d["port"], d["target"], d["flags"], d["tag"], d["value"])
			}
			if bad := check(in); bad != nil {
				return nil, bad
			}
			in["id"] = a.id("rec")
			z.Records = append(z.Records, in)
			return in, nil
		}
		out := []obj{}
		for _, o := range z.Records {
			if n := r.URL.Query().Get("name"); n == "" || o["name"] == n {
				out = append(out, o)
			}
		}
		return out, nil
	}
	i := slices.IndexFunc(z.Records, func(o obj) bool { return o["id"] == p[0] })
	if i < 0 {
		return nil, gone
	}
	switch r.Method {
	case http.MethodDelete:
		z.Records = slices.Delete(z.Records, i, i+1)
		return obj{"id": p[0]}, nil
	case http.MethodPatch:
		fresh := obj{}
		for k, v := range z.Records[i] {
			fresh[k] = v
		}
		for k, v := range in {
			fresh[k] = v
		}
		if bad := check(fresh); bad != nil {
			return nil, bad
		}
		z.Records[i] = fresh
		return fresh, nil
	}
	return z.Records[i], nil
}

func (a *API) rules(r *http.Request, z *Zone, p []string, in obj) (any, *refusal) {
	set := func() obj { return obj{"id": "set" + z.ID, "kind": "zone", "rules": z.Rules} }
	add := func(x obj) { x["id"] = a.id("rul"); z.Rules = append(z.Rules, x) }
	switch {
	case len(p) == 3 && p[0] == "phases" && p[1] == "http_request_cache_settings" && p[2] == "entrypoint" && z.Rules != nil:
		return set(), nil
	case len(p) == 0 && r.Method == http.MethodPost && z.Rules == nil:
		z.Rules = []obj{}
		list, _ := in["rules"].([]any)
		for _, x := range list {
			add(x.(map[string]any))
		}
		return set(), nil
	case len(p) == 2 && p[0] == "set"+z.ID && p[1] == "rules" && r.Method == http.MethodPost:
		if len(z.Rules) >= 10 {
			return nil, &refusal{403, 20217, "exceeded maximum number of rules in the phase http_request_cache_settings: 11 out of 10"}
		}
		add(in)
		return set(), nil
	case len(p) == 3 && p[0] == "set"+z.ID:
		i := slices.IndexFunc(z.Rules, func(o obj) bool { return o["id"] == p[2] })
		if i < 0 {
			return nil, gone
		}
		if r.Method == http.MethodDelete {
			z.Rules = slices.Delete(z.Rules, i, i+1)
		} else {
			in["id"] = p[2]
			z.Rules[i] = in
		}
		return set(), nil
	}
	return nil, gone
}

func (a *API) tunnel(r *http.Request, p []string, in obj) (any, *refusal) {
	if len(p) == 0 && r.Method == http.MethodPost {
		for _, t := range a.Tunnels {
			if t["name"] == in["name"] {
				return nil, &refusal{409, 1013, "You already have a tunnel with this name."}
			}
		}
		a.next++
		t := obj{"id": fmt.Sprintf("00000000-0000-4000-8000-%012d", a.next), "name": in["name"], "status": "inactive"}
		a.Tunnels[t["id"].(string)] = t
		return t, nil
	}
	if len(p) == 0 {
		out := []obj{}
		for _, t := range a.Tunnels {
			out = append(out, t)
		}
		return out, nil
	}
	t := a.Tunnels[p[0]]
	if t == nil {
		return nil, gone
	}
	switch {
	case len(p) == 1 && r.Method == http.MethodGet:
		return t, nil
	case len(p) == 1 && r.Method == http.MethodDelete:
		delete(a.Tunnels, p[0])
		delete(a.Ingress, p[0])
		return t, nil
	case len(p) == 2 && p[1] == "token":
		raw, _ := json.Marshal(obj{"a": Account, "t": p[0], "s": base64.StdEncoding.EncodeToString([]byte("a secret that opens nothing at all"))})
		return base64.StdEncoding.EncodeToString(raw), nil
	case len(p) == 2 && p[1] == "configurations" && r.Method == http.MethodPut:
		a.Ingress[p[0]] = in["config"].(map[string]any)["ingress"]
		return obj{"tunnel_id": p[0]}, nil
	case len(p) == 2 && p[1] == "connections":
		return nil, nil
	}
	return nil, gone
}
