<p align="center"><img src="internal/web/static/logo.svg" width="130" alt="A squirrel flying a small blue plane"></p>
<h1 align="center">Gockpit</h1>
<p align="center">Run your own server without being an expert.<br>A free web hosting panel for websites, databases, e-mail and backups, written in Go.</p>
<p align="center"><a href="https://gockpit.com/#film"><b>▶ Watch the film</b></a> · <a href="https://gockpit.com">Website</a> · <a href="https://gockpit.com/docs/">Documentation</a> · <a href="https://github.com/boracomet/gockpit/releases/latest">Download</a> · <a href="README.tr.md">Türkçe</a></p>
<p align="center"><a href="https://github.com/boracomet/gockpit/actions/workflows/ci.yml"><img src="https://github.com/boracomet/gockpit/actions/workflows/ci.yml/badge.svg" alt="Checks"></a> <a href="https://github.com/boracomet/gockpit/releases/latest"><img src="https://img.shields.io/github/v/release/boracomet/gockpit?label=version" alt="Newest version"></a> <a href="LICENSE"><img src="https://img.shields.io/badge/licence-Apache_2.0-3a6ea5" alt="Licence: Apache 2.0"></a></p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/home-en-dark.jpg">
  <img src="docs/img/home-en.jpg" alt="The start page of Gockpit: load of the server, the websites and whether they are online, and the latest work">
</picture>

## Put it on a server

You need an empty server with Debian 12 or 13, or Ubuntu 22.04 or 24.04, and at least 1 GB of memory. Take 2 GB if it will do e-mail too. As root:

```sh
curl -fsSLO https://github.com/boracomet/gockpit/releases/latest/download/install.sh
sh install.sh
```

The script checks the signature of the program, sets it up and shows the address and the password of your panel. Then [make your first website](https://gockpit.com/docs/first-site/).

> [!NOTE]
> This is an early version. Try it on a server you can do without before you move real websites, and keep a backup somewhere else.

## What you get

- **Websites** with PHP 5.6 to 8.6, Node.js, Python, Go, Ruby, Java, plain files or a container. nginx, Apache and OpenLiteSpeed, together or alone.
- **69 programs with one click**, from WordPress to shops, forums and files. Updates make a backup first and go back by themselves when the site does not answer.
- **Databases**: MariaDB, MySQL, PostgreSQL and MongoDB side by side, with phpMyAdmin or Adminer.
- **E-mail**, only if you want it: mailboxes, spam filter, mail in the browser, and DNS records that are checked for you.
- **Backups** to S3, SFTP, WebDAV, Google Cloud or Azure, encrypted before they leave. Bring back everything or a single file.
- **Customers and resellers** with packages, limits, their own name and logo.
- **Selling**: modules for WHMCS, HostBill, Blesta, WISECP, FOSSBilling and Clientexec, and libraries for a shop of your own.
- **Safety**: every customer is a Linux user of their own and every site has its own sandbox. Passkeys, two-step sign-in, firewall, and the panel behind a VPN if you like.
- **Several servers** in one panel, and accounts that move between them.
- **AI assistants** such as Claude Code, Codex and Cursor can look after it with you, with only the rights you give them.

Coming from cPanel, Plesk, CyberPanel or CloudPanel? Gockpit [brings your websites over](https://gockpit.com/docs/moving/).

It speaks English, Turkish, German and Spanish. Everything works in the browser, in the terminal and as single commands:

```sh
gockpit               # terminal view
gockpit help          # all commands
gockpit doctor        # finds what is wrong and says how to repair it
gockpit update        # newest version; the old one comes back when it does not answer
gockpit uninstall     # takes the panel away and leaves the websites
```

## A look around

<table>
<tr>
<td width="50%" valign="top"><a href="docs/img/apps-en.jpg"><img src="docs/img/apps-en.jpg" alt="Gockpit Apps"></a><br><b>Gockpit Apps</b><br>69 programs with one click, and every download is checked</td>
<td width="50%" valign="top"><a href="docs/img/site-en.jpg"><img src="docs/img/site-en.jpg" alt="A website"></a><br><b>A website</b><br>Certificate, PHP, rules, speed, Git, backups and logs on one page</td>
</tr>
<tr>
<td width="50%" valign="top"><a href="docs/img/files-en.jpg"><img src="docs/img/files-en.jpg" alt="Files"></a><br><b>Files</b><br>Two windows side by side, each with a website of its own</td>
<td width="50%" valign="top"><a href="docs/img/databases-en.jpg"><img src="docs/img/databases-en.jpg" alt="Databases"></a><br><b>Databases</b><br>MariaDB, MySQL, PostgreSQL and MongoDB, and Redis beside them</td>
</tr>
<tr>
<td width="50%" valign="top"><a href="docs/img/server-en.jpg"><img src="docs/img/server-en.jpg" alt="A server"></a><br><b>A server</b><br>Its load, and nginx, Apache or LiteSpeed in front of the websites</td>
<td width="50%" valign="top"><a href="docs/img/customers-en.jpg"><img src="docs/img/customers-en.jpg" alt="Accounts"></a><br><b>Accounts</b><br>Customers and resellers, and what each of them sees</td>
</tr>
<tr>
<td width="50%" valign="top"><a href="docs/img/orders-en.jpg"><img src="docs/img/orders-en.jpg" alt="Orders"></a><br><b>Orders</b><br>Your shop sells, the panel sets it up</td>
<td width="50%" valign="top"><a href="docs/img/ai-en.jpg"><img src="docs/img/ai-en.jpg" alt="AI assistants"></a><br><b>AI assistants</b><br>Only looking, or changing things too</td>
</tr>
</table>

## Three ways to arrange the pages

Everybody picks their own in their account. Whoever worked with cPanel or Plesk finds things where they were.

<table>
<tr>
<td width="33%" align="center"><a href="docs/img/home-en.jpg"><img src="docs/img/home-en.jpg" alt="Gockpit"></a><br><b>Gockpit</b></td>
<td width="33%" align="center"><a href="docs/img/cpanel-en.jpg"><img src="docs/img/cpanel-en.jpg" alt="Like cPanel"></a><br><b>Like cPanel</b></td>
<td width="33%" align="center"><a href="docs/img/plesk-en.jpg"><img src="docs/img/plesk-en.jpg" alt="Like Plesk"></a><br><b>Like Plesk</b></td>
</tr>
</table>

## How much memory it takes

An idle server with Gockpit uses **256 MB, Linux included**. About 50 MB of that are Gockpit and nginx. Databases and e-mail come on top when you add them. [How this was measured, and other panels](https://gockpit.com/docs/memory/).

## What is missing, and what nobody has tried yet

[docs/features.md](docs/features.md) lists everything that is ready and everything that is not. These parts were only tried with stand-ins, not with the real service: the billing programs, Cloudflare accounts, sign-in with Google, and backups to Google Cloud and Azure. LiteSpeed Enterprise was not tried at all. If you use one of them, [tell us how it went](https://github.com/boracomet/gockpit/issues).

## How it is built

Two programs in one file. The **panel** is what people see; it runs as a user without rights and never runs a command. The **engine** runs as root and knows only a fixed list of operations, whose values it checks itself. More servers are joined over TLS where each side knows the key of the other.

Found a hole? Please [report it in private](SECURITY.md).

## Work on it

```sh
go run ./cmd/preview                       # the pages with sample data, http://localhost:8099
scripts/ci.sh                              # format, checks, tests, builds
scripts/lab/up.sh lab debian:12            # a real, empty server in a container
docker exec lab bash /root/lab/check.sh    # installs the panel there and uses it
scripts/ci.sh real debian:13 ubuntu:24.04  # the same for several systems, with everything
```

[CLAUDE.md](CLAUDE.md) says in one page where things are and which rules hold. The guides lie in [docs/guide](docs/guide/en), the landing page in [site](site/README.md).

## Licence

Free software under the [Apache License 2.0](LICENSE). What comes from others stands in [NOTICE](NOTICE). Gockpit is not connected with cPanel, Plesk or the other products named here.
