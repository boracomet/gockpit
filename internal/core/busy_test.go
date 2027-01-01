package core

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTooOften(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	res := func(status int, left, reset string) *http.Response {
		h := http.Header{}
		h.Set("X-RateLimit-Remaining", left)
		h.Set("X-RateLimit-Reset", reset)
		return &http.Response{StatusCode: status, Header: h, Request: &http.Request{URL: &url.URL{Scheme: "https", Host: "api.github.com"}}}
	}
	for _, x := range []struct {
		r    *http.Response
		want string
	}{
		{res(403, "0", "1800000600"), "in 11 minutes"}, {res(429, "0", "1800000600"), "in 11 minutes"}, {res(403, "0", "1799999000"), "in 2 minutes"},
		{res(403, "0", "9999999999"), "in 60 minutes"}, {res(403, "0", "soon"), "in 2 minutes"}, {res(403, "12", "1800000600"), ""}, {res(404, "0", "1800000600"), ""}, {res(200, "0", ""), ""},
	} {
		err := TooOften(x.r, now)
		var e *Error
		if (x.want == "") != (err == nil) || (err != nil && (!errors.As(err, &e) || !strings.Contains(e.Msg.EN, x.want) || !strings.Contains(e.Msg.EN, "api.github.com"))) {
			t.Errorf("%d: %v", x.r.StatusCode, err)
		}
	}
}
