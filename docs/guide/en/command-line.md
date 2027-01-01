---
title: Command line and terminal view
short: Command line
description: Everything the panel can do also works as a command, as JSON for scripts, and in a view for the terminal.
---
Sign in to the server as root over SSH.

## The view for the terminal

```
gockpit
```

It shows websites, files, databases and everything else with the keyboard, without a browser.

## Single commands

```
gockpit status
gockpit sites
gockpit sites add example.com --php 8.4 --app wordpress
gockpit ssl example.com
gockpit logs example.com
gockpit backup example.com
gockpit help
```

`gockpit help` lists all commands. With `--help` behind a command you see its options:

```
gockpit sites add --help
```

## For scripts

`--json` prints JSON. `--as` acts as another person, with that person's rights:

```
gockpit sites --json
gockpit sites add example.com --static --as anna@example.com
```

Every page of the panel has a JSON answer, too:

```
gockpit api GET /sites
```

## From another computer

Programs elsewhere use an app password and the address `/api`. Make one under **AI assistant**, or for a shop under **Orders**. Each call is a request with JSON, see [Selling](selling.md#without-a-library).

## Often needed

| Command | Does |
|---|---|
| `gockpit doctor --repair` | finds what is wrong and repairs what is safe |
| `gockpit password EMAIL` | a new password for the panel |
| `gockpit vpn off` | opens the panel again when you stand outside |
| `gockpit run DOMAIN COMMAND` | runs a command inside a website |
| `gockpit tasks` | what runs in the background |
| `gockpit update` | the newest version of the panel |
