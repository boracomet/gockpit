package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/boracomet/gockpit/internal/engine"
)

// mailboxNotes reads and writes what mailboxes keep beside their letters. The engine starts it as the user of webmail.
func mailboxNotes(ctx context.Context, args []string) error {
	h := engine.NotesHome()
	switch {
	case len(args) == 1 && args[0] == "save":
		var boxes []string
		if err := json.NewDecoder(io.LimitReader(os.Stdin, 8<<20)).Decode(&boxes); err != nil {
			return err
		}
		return h.Save(ctx, boxes, os.Stdout)
	case len(args) == 1 && args[0] == "load":
		bad, err := h.Load(ctx, os.Stdin)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(bad)
	case len(args) == 2 && args[0] == "forget":
		return h.Forget(ctx, args[1])
	}
	return errors.New("save, load or forget DOMAIN")
}
