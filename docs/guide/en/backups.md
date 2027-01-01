---
title: Backups and getting things back
short: Backups
description: Where backups go, how to bring back one file or everything, and what to do when the whole server is lost.
---
## What is in a backup

Everything of an account together: websites, databases, mailboxes, DNS, scheduled tasks and settings. Backups are encrypted before they leave the server. After the first one only what changed travels.

## Choose a place away from the server

A backup on the same disk is lost together with the server. Open **Backups**, then **Places and times**, and add a place:

- S3 and everything that speaks S3, such as Backblaze B2
- SFTP or WebDAV, for instance a storage at home
- Google Cloud or Azure

The panel sends a small file there and back before it saves the place. Google Cloud and Azure were not tried with the real services yet.

Choose times and how many backups stay. Resellers and customers can add places of their own when their package allows it.

## Bring something back

Open the backup and choose: everything, one website, a database, a mailbox, or a single file. On the command line:

```
gockpit backups ACCOUNT
gockpit restore example.com latest --yes
```

Letters that are there now stay. Missing ones are added. Also an account that was deleted can come back as long as its backups are there.

## When the server is lost

For this case the panel makes a backup of itself: accounts, settings and keys in one file, locked with a password. Make this password now, under **Places and times**, and keep it outside the server. **Without it nobody can open the other backups, neither you nor we.**

On a new server, with the file of the panel beside you:

```
gockpit restore panel-backup-file --yes
gockpit restore all
```

The first line asks for the password and brings the panel back. A panel the installation made before is put aside. The second line brings every account back from its newest backup. Does the file lie in S3 or on an SFTP server? `gockpit restore --help` shows how to fetch it from there.

Then lead your domains to the new address.

## Try it

A backup nobody ever opened is a hope. Once in a while bring back a single file and look at it.
