package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/lists"
)

// Postfix knows these numbers: the letter goes back, or it is brought again later.
const (
	exNoUser  = 67
	exRefused = 69
	exLater   = 75
)

// listLetter takes a letter to a mailing list from Postfix. What it says is in the log of the mail server.
func listLetter(args []string) int {
	if len(args) != 2 {
		return exLater
	}
	host, _ := os.Hostname()
	said, err := lists.Deliver(engine.ListHome(), args[0], args[1], os.Stdin, lists.Local(host))
	var never *lists.Never
	switch {
	case err == nil:
		fmt.Println(said)
		return 0
	case errors.Is(err, core.ErrNotFound):
		fmt.Println("5.1.1 There is no such list. / Böyle bir liste yok.")
		return exNoUser
	case errors.As(err, &never):
		fmt.Println("5.7.1 " + never.Why)
		return exRefused
	}
	fmt.Println("4.3.0 " + err.Error())
	return exLater
}

// listPeople shows and changes who is on a list. The engine starts it as the user of the lists.
func listPeople() error {
	var in core.ListChange
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
	if err == nil {
		err = json.Unmarshal(raw, &in)
	}
	if err != nil {
		return err
	}
	var answer struct {
		core.ListPeople
		Error *core.Error `json:"error,omitempty"`
	}
	l, err := lists.Open(engine.ListHome(), in.Address)
	if err == nil {
		answer.ListPeople, err = l.People(in)
	}
	if err != nil && !errors.As(err, &answer.Error) {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(answer)
}
