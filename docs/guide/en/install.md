---
title: Install Gockpit
short: Install
description: One command puts the panel on an empty server. What the server needs, the first sign-in, and how to take the panel away again.
---
> There is no version to download yet. This page describes how it will work from the first release on.

## What you need

- An empty server with Debian 12 or 13, or Ubuntu 22.04 or 24.04.
- At least 1 GB of memory. Take 2 GB when you want databases and mail on it, too.
- The password or key for root. Your provider gave you one.

Take a server without another panel. Gockpit sets up the web server itself, and two panels would fight over it.

## Put it on the server

Sign in over SSH and run these two lines:

```
curl -fsSLO https://github.com/boracomet/gockpit/releases/latest/download/install.sh
sh install.sh
```

The script checks the signature of the program before it starts it. At the end you see an address, an e-mail address and a password:

```
Ready. Open this address in your browser:

  https://203.0.113.10:8443
```

The password is shown only once. Write it down.

## The first sign-in

Your browser warns once. The panel has no name of its own yet, so it uses a certificate it made itself. Go on all the same.

Then do three things:

1. Open **Settings** and enter a name for this server, such as `panel.example.com`. The name has to lead to your server. The panel then gets a real certificate and the warning is gone.
2. Open **My account** and add a second step: a code from your phone, or a passkey.
3. Open **Backups**, then **Places and times**, and make a password for the backup of the panel itself. [Backups](backups.md) says why.

Now [make your first website](first-site.md).

## Updates

The panel shows when a new version is out. One click fetches it, or this command:

```
gockpit update
```

When the new version does not answer, the old one comes back with its data.

## Take the panel away

```
gockpit uninstall
```

Websites, databases and mailboxes stay and keep running. But nobody renews certificates, makes backups or installs updates from then on. Certificates run out after 90 days at most. When you set the panel up again later, it finds the accounts that are there.
