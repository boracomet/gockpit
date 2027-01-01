---
title: When something does not work
short: Help
description: The usual questions: a site does not open, no certificate comes, mail lands in the spam folder, or you are locked out.
---
## Ask the doctor first

Open **Doctor**, or run:

```
gockpit doctor
```

It looks at services, disk, ports, certificates and the settings of the web server, and says how to repair what is wrong. Before a repair you read what it does. It never deletes anything of a customer.

## The site does not open

1. Does the name lead here? The `A` record has to be the address of this server. [Domains](domains.md) shows it. A change can take some hours.
2. Is the page empty, or does it say 502? Then the program of the site does not run. Look into its log: `gockpit logs example.com`
3. Is only one visitor shut out? `gockpit sites try example.com ADDRESS` says which rule it was.

## No certificate comes

Almost always the name does not lead to this server yet, or port 80 is closed at your provider. An old `AAAA` record that leads elsewhere does it, too. Then: `gockpit ssl example.com`

## My letters land in the spam folder

Open the domain under **E-mail**, then **DNS and certificate**, and press **Check them**. Also ask your provider to set the reverse name of your server. [E-mail](email.md) says more.

## I forgot my password

On the page for signing in there is a link, when the panel can send e-mail. Otherwise, on the server:

```
gockpit password you@example.com
```

Did you lose the phone for the second step? Add `--drop-code`.

## I locked myself out

The firewall and the VPN undo a change by themselves when you do not confirm it. If you stand outside all the same, sign in over SSH:

```
gockpit vpn off
gockpit firewall unban YOUR-ADDRESS
```

## The disk is full

The page of the server shows how it filled. Often it is old backups on the same disk: move them to another place and keep fewer here. What you deleted waits in the bin for 30 days and takes space until then.

## GitHub answers this address only a few times an hour

Some programs and updates come from GitHub. It counts by address, and servers of one provider often share theirs. Waiting an hour helps. When it happens again and again, make a key at GitHub that has no rights at all, and give it to both services:

```
systemctl edit gockpit
systemctl edit gockpit-engine
```

Write these two lines into each of them:

```
[Service]
Environment=GITHUB_TOKEN=YOUR-KEY
```

Then run `systemctl restart gockpit-engine gockpit`. The key goes to GitHub and to nobody else.

## What is not there yet

Languages other than English, Turkish, German and Spanish, a catalogue of extensions, paying by card in the site builder's shop, and watching sites from other places of the world.
