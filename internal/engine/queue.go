package engine

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// Mail that waits in Postfix because the other side did not take it yet.

type Waiting struct {
	ID    string `json:"id"`
	Queue string `json:"queue"` // deferred, active, hold …
	At    int64  `json:"at"`
	Size  int64  `json:"size"`
	From  string `json:"from"`
	To    []struct {
		Address string `json:"address"`
		Why     string `json:"why"`
	} `json:"to"`
}

const mostWaiting = 500

var queueID = regexp.MustCompile(`^[0-9A-Za-z]{6,30}$`)

func (e *Engine) queue() {
	add(e, "mail.queue", func(ctx context.Context, _ struct{}, _ func(string)) (any, error) {
		if !exists("/usr/sbin/postqueue") {
			return map[string]any{"list": []Waiting{}, "all": 0}, nil
		}
		s, err := output(ctx, "postqueue", "-j")
		if err != nil {
			return nil, err
		}
		list, all := readQueue(s)
		return map[string]any{"list": list, "all": all}, nil
	})
	add(e, "mail.queue_do", func(ctx context.Context, in struct{ What, ID string }, _ func(string)) (any, error) {
		if in.ID != "" && !queueID.MatchString(in.ID) {
			return nil, core.ErrNotFound
		}
		switch {
		case in.What == "send" && in.ID == "":
			return nil, run(ctx, "postqueue", "-f")
		case in.What == "send":
			return nil, run(ctx, "postqueue", "-i", in.ID)
		case in.What == "remove" && in.ID != "":
			return nil, run(ctx, "postsuper", "-d", in.ID)
		case in.What == "empty" && in.ID == "":
			return nil, run(ctx, "postsuper", "-d", "ALL", "deferred")
		}
		return nil, core.ErrNotFound
	})
}

// readQueue reads one JSON line for each letter and returns the first ones and how many there are.
func readQueue(s string) (list []Waiting, all int) {
	list = []Waiting{}
	for l := range strings.Lines(s) {
		var q struct {
			Name string `json:"queue_name"`
			ID   string `json:"queue_id"`
			At   int64  `json:"arrival_time"`
			Size int64  `json:"message_size"`
			From string `json:"sender"`
			To   []struct {
				Address string `json:"address"`
				Why     string `json:"delay_reason"`
			} `json:"recipients"`
		}
		if json.Unmarshal([]byte(l), &q) != nil || q.ID == "" {
			continue
		}
		if all++; len(list) >= mostWaiting {
			continue
		}
		w := Waiting{ID: q.ID, Queue: q.Name, At: q.At, Size: q.Size, From: q.From}
		for i, t := range q.To {
			if i < 20 {
				w.To = append(w.To, struct {
					Address string `json:"address"`
					Why     string `json:"why"`
				}{t.Address, t.Why})
			}
		}
		list = append(list, w)
	}
	return list, all
}
