<img src="internal/web/static/logo.svg" width="120" alt="">

# Gockpit

A web hosting panel for your own server, written in Go: websites (PHP, Node.js, Python and anything that listens on a port), databases, e-mail, DNS, certificates, backups, customers and resellers. In the browser, in the terminal and as single commands.

**Early and private.** Not released yet.

    go run ./cmd/preview                          # the pages with sample data, http://localhost:8099
    go test ./...                                 # tests
    scripts/lab/up.sh lab debian:12               # a real, empty server in a container
    docker exec lab bash /root/lab/check.sh       # installs the panel there and uses it

On a server (Debian 12 or 13, Ubuntu 22.04 or 24.04), as root: `gockpit setup`.
