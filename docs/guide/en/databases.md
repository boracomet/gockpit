---
title: Databases
short: Databases
description: MariaDB, MySQL, PostgreSQL and MongoDB side by side, phpMyAdmin and Adminer without a second password.
---
## Make one

Open **Databases** and press **New database**. Say for which site it is, so that the backups of the site contain it. The panel shows server, name, user and password. Your program needs these four.

MariaDB is the usual choice. MySQL, PostgreSQL and MongoDB can run beside it. Administrators install them under **Programs**.

WordPress and the other ready programs make their database themselves.

## Look inside

**Open** leads into phpMyAdmin or Adminer, without another password. You see only this one database. The panel itself also shows the tables and runs a command.

## Bring data, take data along

```
gockpit databases import shop shop.sql
gockpit databases export shop shop.sql
```

Both work on the page of the database as well.

## More users

A database can have several users, each with a password of their own. Some may change everything, some may only read:

```
gockpit databases users add shop report --read
```

## From outside

Databases do not answer on the internet. To reach one from your computer, use an SSH tunnel. Programs such as DBeaver and TablePlus can do that. Server and user stand under **File access**.

## Faster sites with Redis

Under **Fast memory for your sites** you switch on Redis or Memcached. Only your own sites reach it. WordPress knows it already: install the plugin Redis Object Cache there.
