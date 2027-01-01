package core

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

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
