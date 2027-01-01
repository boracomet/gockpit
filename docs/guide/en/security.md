---
title: Security
short: Security
description: Second step, firewall, VPN for the panel, countries and rules per site, and what the panel does by itself.
---
## Do these first

1. **A second step.** Under **My account** add a code from your phone or a passkey. Under **Sign-in** you can require it from others, too.
2. **A name for the panel.** Under **Settings**. Passkeys need it.
3. **A backup away from the server.** See [Backups](backups.md).

**Doctor** lists what else is open, each with a reason and, where it is safe, a button.

## Firewall

Under **Security** you close every port that is not in the list. New rules are on trial for a minute. If you do not confirm them, the old ones come back, so you cannot lock yourself out. SSH and the panel always stay open.

Who guesses passwords is locked out by itself.

## The panel behind a VPN

Then the panel opens only for devices you let in, even if somebody knows a password. The websites stay open to everybody.

1. Open **Security**, then **Panel behind a VPN**, and press **Make the VPN**. This closes nothing yet.
2. Add your device. A phone reads a picture, a computer takes a file. The steps for iPhone, Android, Mac, Windows and Linux stand there.
3. Switch the VPN on and open the panel at the address shown.
4. Close the outside. It is closed for one minute on trial first.

Tailscale or the VPN of your company work, too. If you ever stand outside, run this on the server:

```
gockpit vpn off
```

## Each website by itself

- **Countries:** only some, or everybody but some.
- **Rules** by address, country, page and robot, read from the top. Ready ones are there for WordPress.
- **Attack filter** (ModSecurity with the OWASP rules) and a limit for requests.
- A password in front of a site or a folder.

Try a visitor before you save:

```
gockpit sites try example.com 198.51.100.7
```

## What happens by itself

- Every customer is a separate user. Every website runs closed off by itself, with limits of its own.
- The page you see has no rights on the server. A second program does the work and knows only a fixed list of tasks.
- Programs from the internet are checked against a checksum or signature before they are used.
- Updates for security can install themselves every night.
