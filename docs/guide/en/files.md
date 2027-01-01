---
title: Files, SFTP and the terminal
short: Files
description: The file manager with two windows, a bin that keeps things for 30 days, SFTP, FTP, Git and a terminal in the browser.
---
## In the browser

Open **Files**. Drag files and whole folders into the page. Large uploads go on after a break.

- Two windows side by side, each with its own website. Drag from one to the other.
- Search by name or by the text inside.
- Archives: zip and tar.gz are made and unpacked. Look inside first.
- An editor with colours. It checks PHP and JSON before saving.
- What you delete waits in the bin for 30 days.

## With a program on your computer

Use SFTP with FileZilla, WinSCP or VS Code. Open **File access**, set a password or add an SSH key. Server, port and user stand there, too.

FTP is there for old programs only. Give each person an account of their own for one folder.

## With Git

Enter the address of the repository at your site. For a private one, add the key the panel shows as a deploy key. Add the webhook, and every push updates the site:

```
gockpit deploy example.com
```

## Terminal

Open **Terminal** in the menu, or at a website. Commands run with the rights and limits of this account, never as root. It also works on a phone.

A customer sees it only when their package allows it.

## Scheduled tasks

Under **Schedule** commands run by themselves, for instance every night at three:

```
gockpit cron add example.com "0 3 * * *" "php artisan backup"
```
