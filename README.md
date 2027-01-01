<img src="internal/web/static/logo.svg" width="120" alt="">

# Gockpit

[Türkçe](README.tr.md)

A web hosting panel for your own server, written in Go. Websites, databases, e-mail, DNS, certificates, backups, customers and resellers: in the browser, in the terminal and as single commands. Made for people who do not want to learn how a server works.

Guides: [docs/guide](docs/guide/en/install.md), or easier to read at [gockpit.com/docs](https://gockpit.com/docs/).

**Not released yet.** What is ready and what is missing: [docs/features.md](docs/features.md).

## Put it on a server

An empty server with Debian 12 or 13, or Ubuntu 22.04 or 24.04, and at least 1 GB of memory. As root:

    curl -fsSLO https://github.com/boracomet/gockpit/releases/latest/download/install.sh
    sh install.sh

The script fetches the program, checks its signature and shows the address and the password of your panel. It works from the first release on. Until then: `scripts/ci.sh`, copy `dist/gockpit-linux-amd64` to the server and run `./gockpit-linux-amd64 setup` there.

    gockpit                    # terminal view
    gockpit help               # all commands
    gockpit update             # newest version; the old one comes back when it does not answer
    gockpit uninstall          # takes the panel away and leaves the websites

## How it is built

Two programs in one file. The **panel** is what people see; it runs as a user without rights and never runs a command. The **engine** runs as root and knows only a fixed list of operations, whose values it checks itself. Every customer is a Linux user of their own, every site has its own sandbox and limits. More servers are joined over TLS where each side knows the key of the other.

## Work on it

    go run ./cmd/preview                          # the pages with sample data, http://localhost:8099
    scripts/ci.sh                                 # format, checks, tests, builds
    scripts/lab/up.sh lab debian:12               # a real, empty server in a container
    docker exec lab bash /root/lab/check.sh       # installs the panel there and uses it
    docker exec lab bash /root/lab/apps.sh all    # the shop: WordPress in full, then every program is installed and opened
    docker exec lab bash /root/lab/apps-care.sh joomla   # update, password, copy, backup and removal of the programs named
    scripts/ci.sh real debian:13 ubuntu:24.04     # the same for several systems, with everything
    scripts/release.sh 0.2.0 notes.json           # builds and signs a version, publishes nothing

## Licence

Gockpit is free software under the [Apache License 2.0](LICENSE). What comes from others stands in [NOTICE](NOTICE).
