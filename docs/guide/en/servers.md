---
title: Several servers under one panel
short: More servers
description: Add a second server with one command, move accounts between servers, and watch how busy they are.
---
## Add a server

1. Open **Servers** and press **Add a server**. The new machine must be empty, with Debian 12 or newer, or Ubuntu 22.04 or newer.
2. The panel shows a command. Run it as root on the new machine.
3. After some minutes the server stands in the list.

Both servers know each other's key from then on. Nobody else can speak to them. Between them port 8444 has to be open.

All servers of a panel need the same kind of processor: all Intel and AMD, or all ARM.

## Who lives where

You choose the server when you open an account. An account lives on one server with everything it has.

## Move an account

```
gockpit accounts move anna@example.com server-2
```

Files, databases and mail come along. The website is away only for the last short copy. The old server passes visitors and mail on until you delete its copy. Is the DNS looked after elsewhere? Then the customer reads which record to change.

## How busy is it?

The page of a server shows processor, memory, disk and traffic for a day up to a year, and in how many days the disk is full. Say from which level on you want a message. Messages come by e-mail, Telegram, Slack or Discord, see **Notifications**.

## Choose the web server

nginx is the usual one. Apache and OpenLiteSpeed can run beside it, each site with its own. Or you use only one for everything. Administrators choose that at the server.
