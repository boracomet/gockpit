---
title: E-mail with your own domain
short: E-mail
description: Make mailboxes, set up phones, and the DNS records without which your letters land in the spam folder.
---
## Turn mail on

1. Open **E-mail** and press **Add a domain**. The programs for mail are installed the first time.
2. Press **New mailbox** and choose a name and a password.
3. Open **DNS and certificate** and add the records it shows. When the DNS is on this server, one click does it.

Mail takes memory: the server should have 2 GB.

## Why the records matter

| Record | Says |
|---|---|
| MX | where letters for your domain go |
| SPF | which servers may send for it |
| DKIM | that a letter was not changed on the way |
| DMARC | what receivers do with forged letters |

Without them many receivers throw your letters away. **Check them** tells you which one is missing.

Your provider sets one more: the reverse name of your server's address (PTR). It should be the name you gave the server under **Settings**. Some providers also close port 25, and then no letter leaves. Ask them to open it, or send through another mail server: the panel can do that for all mail or for one domain.

## Phone and computer

Each mailbox has a page that sets up iPhone, iPad and Mac with one tap. Thunderbird and Outlook find the settings by themselves. To type them in:

| | Server | Port |
|---|---|---|
| Receive (IMAP) | `mail.example.com` | 993 |
| Send (SMTP) | `mail.example.com` | 465 |

The user name is the whole address. Calendars and contacts work with the same address and password.

## In the browser

Press **Open** at a mailbox. The owner of the account needs no second password for it.

## Spam, filters and lists

Say for a domain or a mailbox how strict the filter is, and who is never or always spam. It learns from what you move into the spam folder. There are also forwards, automatic answers, filters, an address that catches everything, and mailing lists.

## What happened to a letter?

```
gockpit mail trace someone@example.com
```

It shows whether the letter went out, waits or was refused, and why.

## Bring a mailbox over

The panel fetches all letters from your old provider. You may do it again until the last day, nothing arrives twice:

```
gockpit mail fetch info@example.com --host imap.old.example --password '…'
```
