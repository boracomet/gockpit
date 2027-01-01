---
title: Move from another panel
short: Moving here
description: Bring websites, databases and mailboxes from cPanel, Plesk, CyberPanel, CloudPanel or a server without a panel.
---
Gockpit first shows what it found and what cannot come along. Nothing happens before you say so. The old server is not changed.

> The import was built after the public documentation of the other panels and tested with archives made for the test. Not with one of a real server yet. Try one site first, and keep the old server until everything works.

## From cPanel, Plesk or CyberPanel

1. Make a full backup in the old panel. cPanel: **Backup**, then **Download a Full Account Backup**. Plesk: **Backup & Restore**, as one file. CyberPanel: **Create Backup**.
2. In Gockpit open **Websites** and choose to bring a site from elsewhere. Pick the file.
3. Look through the list: sites, databases, mailboxes with their mail, DNS, scheduled tasks and FTP accounts.
4. Choose the account it goes to, or make a new customer from it. Then start.

Most passwords come along. The list names the ones that do not.

## From CloudPanel and everything else

The panel signs in to the old server over SFTP or FTP and copies the folder of one website. Add an SQL dump of the database:

```
gockpit import from sftp old.example.com /home/shop/htdocs/shop.example.com --domain shop.example.com --login shop
gockpit import database shop.sql
gockpit import start
```

## From nginx or Apache without a panel

Gockpit reads the settings of the web server and makes the same sites from them. Line by line you see what stays the same, what becomes a little different and what is left out.

```
gockpit takeover
```

Without `--yes` it only shows the list. Databases do not come along this way.

## Rules from .htaccess

They work with nginx, too. The panel translates them and follows the file when it changes. You can also translate a file by itself:

```
gockpit convert .htaccess
```

## Change the name last

Look at the site here first, while the domain still leads to the old server. When everything is right, change the `A` record. Visitors move over within minutes to a few hours.
