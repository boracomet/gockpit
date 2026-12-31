package stand

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/wire"
)

// shell plays a terminal: it repeats what is typed and knows a handful of words.
func (e *Engine) shell(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	s, err := wire.Accept(w, r, &raw)
	if err != nil {
		return
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Keep(ctx)
	e.mu.Lock()
	e.calls = append(e.calls, Call{"term.open", raw})
	f := e.Answers["term.open"]
	e.shells++
	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.shells--; e.mu.Unlock() }()
	if f != nil {
		if _, err := f(raw); err != nil {
			_ = s.Say(wire.End, wire.Line{Done: true, Err: core.AsError(err)})
			return
		}
	}
	var in engine.Term
	_ = json.Unmarshal(raw, &in)
	name, sign := in.Account, "$"
	if in.Root {
		name, sign = "root", "#"
	} else if in.Site != 0 {
		name = "site-" + strconv.FormatInt(in.Site, 10)
	}
	say := func(text string) { _ = s.Write(wire.Data, []byte(text)) }
	prompt := "\x1b[1;32m" + name + "@panel\x1b[0m:\x1b[1;34m~\x1b[0m" + sign + " "
	_ = s.Write(wire.Open, []byte("{}"))
	say(prompt)
	line := ""
	for {
		kind, b, err := s.Read()
		if err != nil || kind == wire.End {
			return
		}
		if kind == wire.Size {
			_ = json.Unmarshal(b, &in.Window)
			continue
		}
		for _, c := range string(b) {
			switch c {
			case 3:
				say("^C\r\n" + prompt)
				line = ""
			case 4:
				_ = s.Say(wire.End, wire.Line{Done: true})
				return
			case 127:
				if r := []rune(line); len(r) > 0 {
					line = string(r[:len(r)-1])
					say("\b \b")
				}
			case '\r', '\n':
				say("\r\n")
				words := strings.Fields(line)
				line = ""
				if len(words) > 0 {
					switch words[0] {
					case "exit":
						_ = s.Say(wire.End, wire.Line{Done: true})
						return
					case "size":
						say(fmt.Sprintf("%d %d\r\n", in.Rows, in.Cols))
					case "flood":
						n, _ := strconv.Atoi(words[len(words)-1])
						for n > 0 {
							k := min(n, 32<<10)
							if s.Write(wire.Data, []byte(strings.Repeat("x", k))) != nil {
								return
							}
							n -= k
						}
						say("\r\nend of the flood\r\n")
					case "colours":
						for i := range 16 {
							say(fmt.Sprintf("\x1b[%dm%-8d\x1b[0m\x1b[38;2;%d;120;%dmrgb\x1b[0m \x1b[48;5;%dm  \x1b[0m\r\n", map[bool]int{true: 30 + i, false: 82 + i}[i < 8], i, i*16, 255-i*16, i))
						}
					default:
						say("bash: " + words[0] + ": command not found\r\n")
					}
				}
				say(prompt)
			default:
				line += string(c)
				say(string(c))
			}
		}
	}
}

// Shells is how many terminals are open right now.
func (e *Engine) Shells() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shells
}
