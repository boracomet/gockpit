// preview shows the pages with sample data and a stand-in for the engine, only on this computer. It changes nothing.
//
//	go run ./cmd/preview        http://localhost:8099, bora@panel.example or defne@kahve.example, see stand.Password
//	go run ./cmd/preview tui    the terminal view with the same data
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/stand/live"
	"github.com/boracomet/gockpit/internal/tui"
)

func main() {
	port, _ := strconv.Atoi(os.Getenv("PORT")) // several copies of the code can show their pages at the same time
	if port == 0 {
		port = 8099
	}
	l, err := live.Start(context.Background(), port)
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "tui" {
		err := tui.Run(context.Background(), api.New("tr"), os.Stdin, os.Stdout)
		l.Stop()
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	log.Printf("http://localhost:%d", port)
	log.Fatal(http.ListenAndServe("127.0.0.1:"+strconv.Itoa(port), l.Web.Handler()))
}
