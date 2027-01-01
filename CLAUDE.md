# Gockpit

A web hosting panel in Go, for people who know nothing about servers. It should feel like CloudPanel and have every feature of cPanel, Plesk, CyberPanel and CloudPanel. `docs/features.md` says what is ready and what is missing: keep it true.

## How it is built

- **Panel** (`internal/panel`, `internal/web`, `internal/store`): user `gockpit`, port 8443. **Engine** (`internal/engine`): root, fixed typed operations over `/run/gockpit/engine.sock`; other servers over mutually pinned TLS on 8444. The panel never runs a command itself.
- Pages are Gin templates in `internal/web/templates`, without inline script or style (strict CSP). Every page also answers JSON at the same URL; the command line (`cmd/gockpit/cli.go`) and the terminal view (`internal/tui`) use that. A new feature belongs into all three.
- Two languages everywhere: `core.T("en", "tr")`, `{{t "en" "tr"}}`. Others lie in `internal/core/words`; `go run ./cmd/words` says what is missing there. Put values in with `core.Tf`, never glue sentences together. Short, plain sentences: say what a thing does, not what it is called. Rare settings are folded away.
- The name of the product stands only in `internal/brand/brand.go`.
- `internal/stand` is a stand-in engine for tests and for `go run ./cmd/preview` (http://localhost:8099).
- Colours are the variables in `internal/web/static/app.css`: blue can be pressed, apricot shows where you are. Never plain black and white. The logo is a squirrel in a small plane.

## Rules

- One Linux user per customer. A customer never reaches files, databases, mail or processes of another one, and everything inside a customer's folder is hostile for the engine (links, names, sizes): open files as `internal/engine/files.go` does.
- Services without a password stay out of reach of customers' programs: `closedPorts` in `internal/engine/firewall.go`.
- Things from the internet are checked against a published checksum or signature.
- Memory counts: panel and engine together use about 58 MB. Measure when you add something that stays in memory.
- Build with `-tags nomsgpack`.

## Checks

- `scripts/ci.sh`: format, vet, known holes, tests with the race detector, builds. GitHub runs the same on every push.
- `scripts/lab/up.sh NAME debian:12`, then `docker exec NAME bash /root/lab/check.sh`: a real empty server in a container. `scripts/ci.sh real debian:12 ubuntu:24.04` does it for several. New features get lines in `check.sh`.
- Only remove containers you started.
