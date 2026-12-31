package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/panel"
)

// AI programs and their app passwords.

func aiList(c *cmd) error {
	var v struct {
		Programs []panel.Token `json:"programs"`
		Address  string        `json:"address"`
	}
	if err := c.Get(c, "/ai", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, t := range v.Programs {
		may, used := tr("looks and changes", "bakar ve değiştirir"), tr("never used", "hiç kullanılmadı")
		if t.ReadOnly {
			may = tr("only looks", "yalnızca bakar")
		}
		if t.Used != 0 {
			used = when(t.Used)
		}
		rows = append(rows, []string{id(t.ID), t.Name, may, used})
	}
	return c.show(v, []string{tr("NUMBER", "NUMARA"), tr("NAME", "AD"), tr("MAY", "YETKİ"), tr("LAST USED", "SON KULLANIM")}, rows)
}

func aiAdd(c *cmd) error {
	may := "look"
	if c.on("change") {
		may = "change"
	}
	return c.done(c.Post(c, "/ai", map[string]string{"program": c.get("for"), "name": strings.Join(c.args, " "), "may": may}))
}

func aiRemove(c *cmd) error {
	n, err := strconv.ParseInt(c.args[0], 10, 64)
	if err != nil {
		return say("Say its number.", "Numarasını yazın.")
	}
	return c.done(c.Post(c, "/account/tokens/"+id(n)+"/remove", nil))
}

// mcpLines lets an AI program use the panel through a terminal, for instance over SSH: one message in a line, each way.
func mcpLines(c *cmd) error { return speak(c, os.Stdin, os.Stdout) }

func speak(c *cmd, from io.Reader, to io.Writer) error {
	in := bufio.NewReaderSize(from, 64<<10)
	var out sync.Mutex
	var all sync.WaitGroup
	defer all.Wait()
	for {
		line, err := in.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			all.Go(func() { // long work must not hold the next question up
				b, err := c.Speak(c, line, c.on("look"))
				if err != nil {
					var q struct {
						ID json.RawMessage `json:"id"`
					}
					if json.Unmarshal(line, &q) != nil || len(q.ID) == 0 {
						return
					}
					b, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": q.ID, "error": map[string]any{"code": -32603, "message": api.ErrAway.Msg.In(locale)}})
				}
				if len(b) == 0 {
					return
				}
				out.Lock()
				defer out.Unlock()
				fmt.Fprintf(to, "%s\n", b)
			})
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
