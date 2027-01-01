---
title: Domains, DNS and certificates
short: Domains
description: Lead a domain to your server, keep its DNS here or elsewhere, and how certificates come by themselves.
---
## Two ways

**The DNS stays where you bought the domain.** This is the easy way. You add one or two records there.

**The DNS moves to your server.** Then the panel writes all records itself, for mail too. You need two name servers.

## The easy way

Add these records where you bought the domain. Use the address of your own server:

| Name | Kind | Value |
|---|---|---|
| `@` | A | 203.0.113.10 |
| `www` | A | 203.0.113.10 |

Does your server have an IPv6 address? Then add the same two with the kind `AAAA`. Leave them out when it has none, otherwise some visitors reach nothing.

## DNS on your server

1. Open **Settings**, then **Name servers**, and enter two names, such as `ns1.example.com` and `ns2.example.com`.
2. Open **Domains** and add the domain. The usual records are there at once.
3. Enter the two names where you bought the domain.

Does the domain have records elsewhere already? **Take over records** asks the name servers that answer now and shows a list first.

A second server that answers too keeps your domains reachable when the first one is away. Under **Second name server** another server of this panel becomes that with one click.

## Certificates

They come from Let's Encrypt, cost nothing and renew themselves. Nothing has to be switched on. When none comes, the name usually does not lead to this server yet. The page of the certificate says what is wrong, and you can try again there:

```
gockpit ssl example.com
```

You can also use a certificate of your own. A certificate for all names under a domain (`*.example.com`) needs the DNS here or at a linked Cloudflare account.

## Cloudflare

Link your account with an API token under **Cloudflare**. Then the panel makes the records there, clears the cache and switches the attack mode. Visitors keep their real address in the logs.

> This was tested against a stand-in for Cloudflare, not with a real account yet.
