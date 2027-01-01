---
title: How much memory it takes
short: Memory compared
description: Gockpit takes 256 MB for the whole server at rest, Linux included. How it was measured, and what the numbers of other panels say.
---
All numbers on this page are for the **whole server, Linux included**, at rest and without a single website.

| | Memory in use | Measured by |
|---|---:|---|
| Empty Debian 13 | 205 MB | us |
| **Gockpit** | **256 MB** | us |
| Virtualmin | 705 MB | DreamHost |
| CloudPanel | 960 MB | DreamHost |
| HestiaCP | 1,685 MB | DreamHost |

45 MB of our 256 MB are Gockpit itself. The rest is Linux and nginx.

## How it was measured

We and [DreamHost](https://www.dreamhost.com/guides/lamp/leaving-cpanel-control-panels-on-a-vps/) did it in the same way, each on machines of our own: a fresh Debian 13 (ARM) with 2 processors and 4 GB, ten quiet minutes, then the total memory minus what is still available, several times, and the middle value. DreamHost measured on 20 October 2026, we on 31 December 2026. DreamHost's empty Debian took 210 MB, ours 205 MB, so the two fit together.

## What the comparison does not say

- **Not everybody starts with the same.** CloudPanel, Virtualmin and HestiaCP start with a database, and HestiaCP with mail and a virus filter, which alone takes 981 MB. Gockpit starts with the web server only and adds database and mail when you need them. Then it takes more, too.
- **It is rest.** Websites and visitors need memory in every panel, usually far more than the panel.
- One run each, on one kind of machine.

To see it on your own server, run this before and after you add something:

```
free -m
```

## And cPanel and Plesk?

We know of no measurement that says how it was done. [Panelica](https://panelica.com/blog/server-panel-performance-benchmark-2026-panelica-cpanel-plesk-directadmin), the maker of another panel, collected numbers from different places in March 2026: 800 to 1,500 MB at rest for cPanel, 600 to 1,200 MB for Plesk. They are a rough idea, not a test: the same list gives CloudPanel less than DreamHost measured.

What the makers ask for at least:

| | Minimum |
|---|---|
| [cPanel & WHM](https://docs.cpanel.net/installation-guide/system-requirements-almalinux/) | 2 GB, 4 GB recommended |
| [Plesk for Linux](https://docs.plesk.com/en/release-notes/system-requirements/) | 1 GB and 1 GB of swap |

This is what the server should have, not what the panel uses. So it must not be set beside the numbers above. For Gockpit we ask for 1 GB.

Earlier this site showed about 920 MB for cPanel and 500 to 700 MB for Plesk. The page they came from no longer names these numbers, so we took them out.
