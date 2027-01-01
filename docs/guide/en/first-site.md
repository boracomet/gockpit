---
title: Your first website
short: First website
description: A website in two answers: its name and what it runs on. PHP, WordPress, Node.js, Python, plain files or a container.
---
## Make it

Open **Websites** and press **New website**. Two answers are enough: the name of the site and what it runs on.

| Choice | For |
|---|---|
| PHP | WordPress, Laravel, shops and most ready-made sites. Versions 5.6 to 8.6, with ionCube when you need it. |
| Node.js | Next.js, Express and other JavaScript programs |
| Python | Django, FastAPI, Flask |
| Plain files | HTML, CSS and pictures without a program |
| Forward | Visitors stay on your domain and see what another address shows. |
| Container | Ready-made programs, as for Docker, but without Docker |
| Other program | Go, Ruby, Java, .NET or anything that listens on a port |

What is missing on the server is installed now. You need not prepare anything.

## Lead the domain to it

A domain has to know your server. Where you bought the domain, add a record of the kind `A` with the address of your server. [Domains](domains.md) shows it step by step.

As soon as the name leads here, the site gets a certificate from Let's Encrypt and opens with https. It renews itself.

No domain yet? The page of the site can make a test address at Cloudflare. It needs no account and ends by itself.

## Install WordPress or another program

Choose the program while you make the site, or open **Gockpit Apps** later. There are 69 free programs: blogs, shops, forums, file storage, statistics and more. Each download is checked before it is used.

Under **My programs** you see whether something newer is out. Before an update a backup is made. When the site does not answer afterwards, the old state comes back by itself.

## Bring your own files

- **Files** in the browser: drag files and folders into it, or unpack an archive there.
- **SFTP**: [Files](files.md) says how to sign in.
- **Git**: enter the address of your repository at the site. With the webhook every push updates the site.

The folder visitors see is usually `public`. The file manager opens there.

## Start a program of your own

Node.js, Python and other programs need a start command, for example:

```
npm start
```

The panel tells your program in `$PORT` on which port to listen. When the program stops, it is started again. What it writes stands in the logs of the site.

## Run a container

Choose the container, enter an image such as `nginx:1.29`, and say which folders it may keep. Up to five more containers can stand beside it, also from a compose file with ready images. When a newer image does not answer, the old one comes back.
