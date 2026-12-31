// A stand-in for the API of Cloudflare inside a lab server. cloudflare.sh starts it.
//
//	curl http://127.0.0.1:8090/see/NAME    the records of a name
//	curl http://127.0.0.1:8090/calls       what was asked so far
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/boracomet/gockpit/internal/cloudflare/cftest"
)

func main() {
	a := cftest.New(os.Args[1:]...)
	http.Handle("/client/v4/", a)
	http.HandleFunc("/see/{name}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, strings.Join(a.Find(r.PathValue("name")), "\n"))
	})
	http.HandleFunc("/calls", func(w http.ResponseWriter, _ *http.Request) {
		a.Look(func() { fmt.Fprintln(w, strings.Join(a.Calls, "\n")) })
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:8090", nil))
}
