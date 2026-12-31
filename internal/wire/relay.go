package wire

import (
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/boracomet/gockpit/internal/core"
)

// Refused is set on answers that come from the engine itself, not from what it asked.
const Refused = "X-Engine-Refused"

// Relay hands a whole request on to the engine at path and gives its answer back. ask may change the request on its way,
// answer the answer. fail gets what the engine itself refused.
func (c *Client) Relay(w http.ResponseWriter, r *http.Request, path string, ask func(*http.Request), answer func(http.Header), fail func(error)) {
	to, err := url.Parse(c.base)
	if err != nil {
		fail(err)
		return
	}
	p := httputil.ReverseProxy{
		Transport:     c.http.Transport,
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.URL.Path, p.Out.URL.RawPath = to.Scheme, to.Host, path, ""
			p.Out.URL.RawQuery = p.In.URL.RawQuery // as it came, not tidied up
			ask(p.Out)
		},
		ModifyResponse: func(res *http.Response) error {
			if res.Header.Get(Refused) != "" {
				return answerError(res)
			}
			answer(res.Header)
			return nil
		},
		ErrorHandler: func(_ http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				if e := core.AsError(err); e.Status == 500 {
					err = errAway.With(err)
				}
				fail(err)
			}
		},
	}
	p.ServeHTTP(w, r)
}
