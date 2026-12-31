package core

// CacheKind is a fast memory that a customer can have for the own sites.
type CacheKind struct {
	Name  string `json:"name"` // also the name of the program that has to be installed
	Title string `json:"title"`
	Env   string `json:"env"` // the variable that tells the sites where it is
	Note  Text   `json:"note"`
}

var CacheKinds = []CacheKind{
	{"redis", "Redis", "REDIS_URL", T("For WordPress, Laravel, Node.js and most other programs.", "WordPress, Laravel, Node.js ve çoğu program için.")},
	{"memcached", "Memcached", "MEMCACHED_SOCKET", T("Simpler, for programs that ask for it by name.", "Daha basit; adıyla isteyen programlar için.")},
}

// Cache is how one of them stands on a server for one customer.
type Cache struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"` // the program is on the server
	Memory    int    `json:"memory"`    // MB, 0 = off
	Most      int    `json:"most"`      // MB it may get
	Used      int64  `json:"used"`      // bytes it takes right now
	Socket    string `json:"socket"`
	URL       string `json:"url"` // what stands in the variable
	Running   bool   `json:"running"`
}

// Sizes are the ones to choose from on the page.
func (c Cache) Sizes() (out []int) {
	for _, mb := range []int{32, 64, 128, 256, 512, 1024} {
		if mb <= c.Most {
			out = append(out, mb)
		}
	}
	if out == nil {
		out = []int{c.Most}
	}
	return out
}
