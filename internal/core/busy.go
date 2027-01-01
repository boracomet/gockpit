package core

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

// AskAs puts the key from the variable GITHUB_TOKEN of the service onto a question for GitHub, if there is one: GitHub then
// counts by key and not by address. Nobody else gets to see it, and Go takes it off when an answer leads to another host.
func AskAs(req *http.Request) {
	if t := os.Getenv("GITHUB_TOKEN"); t != "" && req.URL.Scheme == "https" && req.URL.Host == "api.github.com" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
}

// TooOften is the error for an answer that says this server asked too often, nil for every other one. GitHub counts by
// address, and servers of one house often share theirs, so this happens to people who did nothing wrong.
func TooOften(res *http.Response, now time.Time) error {
	if (res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusTooManyRequests) || res.Header.Get("X-RateLimit-Remaining") != "0" {
		return nil
	}
	at, _ := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64)
	wait := min(max(int(time.Unix(at, 0).Sub(now).Minutes())+1, 2), 60)
	host := res.Request.URL.Hostname()
	return (&Error{Status: http.StatusBadGateway, Code: "busy", Msg: Tf("%s answers this address only a few times an hour, and that is used up. It works again in %d minutes at the latest.", "%s bu adrese saatte yalnızca birkaç kez yanıt veriyor ve hak doldu. En geç %d dakika sonra yeniden çalışır.", host, wait)}).With(fmt.Errorf("status %d", res.StatusCode))
}
