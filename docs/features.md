# What Gockpit has, and what it does not have yet

Compared on 31 December 2026 with the documentation of cPanel & WHM (C), Plesk Obsidian (P), CyberPanel (Y) and CloudPanel (L).
The letters say who has it; they rest on public documentation, not on a test of those panels.

## Ready

- Sites: PHP 5.6 to 8.6 with ionCube, Node.js, Python, Go, Ruby, Java, static files, reverse proxy; 13 programs to install, WordPress first
- nginx, Apache, OpenLiteSpeed, LiteSpeed Enterprise (not tested, it needs a licence); one alone, or a different one for each site
- Certificates from Let's Encrypt, wildcards, own certificates; own names, aliases, redirects, suspend page
- Redirects for a page, a folder or a whole name, one main address, password for a site or a folder, hotlink protection, own error pages, robots, free PHP settings and extensions per site
- Who gets in, per site: only some countries or everybody but some, rules by address, country, page, kind of request and robot, read from the top as in a firewall, ready ones for WordPress, and a try-out for any visitor (not with LiteSpeed Enterprise in front)
- Rules about addresses, headers and files without knowing a web server: a form, ready ones, and the .htaccess file of the site, which works with nginx too and is followed when it changes. Rules of another server (.htaccess or nginx) are translated line by line, and those of a site can be written out for Apache, nginx or OpenLiteSpeed (not tested with LiteSpeed Enterprise)
- Take over the sites of an nginx or Apache that ran without a panel: from this server, from a disk that hangs on it, from an archive or as text. A list says first what stays the same, what becomes a little different and what is left out, line by line; then the chosen sites are made like new ones, with their files when those are on this server. The old settings are only read. Databases do not come along, and a program (Node.js, Python) of another server gets a site, but its owner uploads and starts it; one on this server keeps running and is shown. Lua, njs, macros of Apache (mod_macro) and settings of OpenLiteSpeed are not read. Tried on Debian 13 with settings written for the test: old and new answer compared address by address, the new sites behind nginx, Apache and OpenLiteSpeed; not tried with settings of real customers, with LiteSpeed Enterprise, or with /etc/httpd of AlmaLinux and its relatives
- Blocked addresses, request limit, ModSecurity with the OWASP rules, page cache
- A terminal in the browser for a website or a whole account, with the rights and limits of its commands and SSH, for one person or a package on or off; for administrators also as root of a server after the password or a passkey. Works with a phone keyboard. It ends when the page closes or the connection breaks
- HTTP/3 with Nginx (where the system's package has it: Debian 13 and newer, not Debian 12) and LiteSpeed, a switch for the server and one per site. Apache has none, and the page says so. A site that opens only through Cloudflare does not listen to it with Nginx. LiteSpeed has one port for all: a site that is switched off is no longer announced, but answers whoever insists, by the same rules
- Smaller pictures: browsers that know AVIF or WebP get a small copy of a JPEG or PNG, made in the background by the customer's own user within the limits of the package. The copies count as disk space, go with the original, stay out of backups and archives and are made anew after a restore; the page says how much they save. Not for sites that hand out their files themselves, not for visitors through Cloudflare, not for pictures above 40 megapixels; with LiteSpeed not for pictures a rule in .htaccess could touch (not tested with LiteSpeed Enterprise)
- A file manager with one window or two side by side, each with its own folder and its own website: copy and move by button, dragging or keyboard; tree, tiles with pictures, filter, search by name and text; a bin that keeps things for 30 days; uploads of files and whole folders in parts, which go on after a break, and from an https address; zip, tar.gz and tar.zst (tar, tar.bz2 and tar.xz are only opened) with a look inside first; rights in words; long work with progress that can be stopped. An editor with colours, several open files and a check of PHP and JSON before saving. It works as the customer in a program of its own, which ends when nobody uses it. The basics work without scripts, and all of it on the command line, for AI programs, and in the terminal view with two windows
- Git with key and webhook, FTP, SFTP, SSH keys, command line per package, scheduled tasks, logs, statistics
- MariaDB, MySQL 8.4, PostgreSQL and MongoDB 9 side by side, with a table view, own commands, import and export. MySQL and MongoDB come straight from their makers, checked and kept up to date; MongoDB needs a processor with AVX or ARMv8.2
- phpMyAdmin and Adminer, chosen by the administrator: opened from the page of a database with a ticket that works once, run as the customer, see only that database, answer at port 8445 apart from the panel and behind the same door as it when the panel needs the VPN
- A Redis and a Memcached of a customer's own: behind a socket only this customer can open, inside the memory limit, known to all sites as `REDIS_URL` and `MEMCACHED_SOCKET` and to WordPress
- Mail: mailboxes, forwards, catch-all, replies, DKIM, SPF, DMARC, spam filter. DNS: zones, DNSSEC, own name servers
- DNS records of all usual kinds with a form that explains them (A, AAAA, CNAME, ALIAS, MX, TXT, SRV, CAA, NS, PTR, TLSA, SSHFP); a template for new domains, for the administrator and for each reseller; records taken over from a zone file or from the name servers that answer now, with a list before anything happens, and written out as a zone file; a second name server, one of this panel with one click or a foreign one with a key, and whether it is up to date (a foreign one has to be told about new domains by hand)
- Backups at night and by hand, restore, copy to S3
- Administrator, reseller, customer; packages; limits for processor, memory, processes, disk space, disk operations (IOPS) and disk speed; every site in its own sandbox: it sees neither the files, settings, logs and programs of other customers nor those of the other sites of the same customer. A customer with a command line reads all their own sites, and sees the names of programs of others in the list of processes
- A package can leave parts of the panel out (mail, domains, databases, FTP, SSH, schedule, backups, Cloudflare, Git, AI programs …): they are gone from every menu and refused at the address, for the command line and AI programs too. SSH, FTP and AI programs let nobody in from then on; mailboxes, databases and jobs that are there go on
- More than the package for one account (5 GB, two websites, SSH …): added on top, shown where the use is shown, and it stays when the package changes. A reseller gives it out of what they have
- Traffic a month as a limit: counted from the logs of the web server, letters at 80 and 100 %, the websites pause or stay open as the package says, twelve months to look back
- Resellers have addresses of their own for the panel, with own certificate; only they and their customers sign in there; the administrator adds them or lets the reseller do it
- Own name, logo and colour for resellers and for the whole panel: on the sign-in page, for their customers after signing in too, and in letters with the logo inside. The colour is made darker or lighter until it can be read on light and dark pages
- Sign-in with passkeys and with Google (each reseller with an own Google client; not tried with the real Google yet), two-step sign-in with an app or a passkey, recovery codes; passkeys and Google need the name of the panel, so not at its address in the VPN; the second step can be a duty for staff, for everybody or for the customers of a reseller
- A team for every account: other people sign in with their own e-mail address and work there. Ready roles (everything, websites and files, e-mail, databases, only looking) or single parts, for all websites or only some. The panel hides the others. All websites of an account belong to one Linux user: a program in one of them cannot read the others, but it can stop them, so who has to be kept apart for certain gets an account of their own. One list says for every address who may use it, for pages, command line, API and AI programs alike. What each one did stands in the activity log
- Sessions, tokens, activity log, firewall with a minute to change your mind, lock-out of password guessers
- The panel behind a VPN, for those who want it: WireGuard on this server with one click, a key for each device as a QR code or a file with steps for iPhone, Android, Mac, Windows and Linux, or a VPN that is there already (Tailscale, a company, a fixed address). Only administrators need it, or everybody. It closes only for somebody who came through, for a minute at first, and `gockpit vpn off` opens it again
- Every site is watched, every 1, 5 or 15 minutes: from the server itself and by its name from there, with a page and a word of your choice; share of the time it was up, last outages, a message after two bad looks and one when it is back
- Messages by e-mail, Telegram, Slack, Discord or to an address of your own (signed), each person and place with their own choice: site down, certificate, disk, load of a server, package, backup, virus scan, service, sign-in from a new place; forgotten password, invitations
- A doctor that finds what is wrong and repairs it after saying how: services, settings of the web server, ports, disk, firewall, clock, security updates, spare memory, files and rights of sites, certificates, its own database, leftovers; a small one for customers and their sites
- Advice of the doctor about safety, each piece with a reason and, where it is safe, a button: root by password, firewall off, databases open to everybody, updates by hand, a restart that waits, a system or a PHP whose end has come, administrators without a second step, no name, no backup elsewhere. What somebody wants to keep goes aside
- History of a server for a day, a week, a month, three months or a year: processor, memory, disk and traffic, the busiest moment, and in how many days the disk is full. Own levels for warnings about disk, memory and processor
- A watchdog: services that crash come back, those that hang are restarted at most three times an hour, what you stop stays stopped
- Updates of the system by hand or, for security, every night
- New versions of the panel itself: signed, fetched from the page, the command line or at night, or from a file you bring; the old one comes back with its data when the new one does not answer. There is no published version yet
- The panel's own data in SQLite or in PostgreSQL, moved from one to the other with one command
- Test address for a site from Cloudflare, without an account and behind a home router; it ends by itself
- Cloudflare with an own API token: domains and DNS records, records that follow the sites, wildcard certificates by DNS, encryption mode, clear the cache, development and attack mode, files and whole pages at Cloudflare, pools of its paid load balancing, a lasting tunnel for a server without open ports (all this is tested against a stand-in for its API, not with a real account)
- The real address of visitors behind Cloudflare in nginx, Apache and OpenLiteSpeed, and sites that open only through Cloudflare
- A proxy site with several targets: weights, a silent one is left out, visitors that stay at theirs (LiteSpeed goes by the room each target has left, so weights hold only roughly there, and visitors cannot stay)
- AI programs (Claude Code, Codex, Cursor and others that speak MCP) for administrators, resellers and customers: an app password each, only looking or changing too, taken back with one click
- A virus scan with ClamAV: by hand or every night, runs as the customer and leaves nothing in memory, locks files up and brings them back
- An API for other programs with the same app passwords, described as OpenAPI for each account, and a module for WHMCS with one-click sign-in for its clients (tried with a stand-in for WHMCS)
- Several servers under one panel, JSON for every page, command line, terminal view, layouts arranged like cPanel and Plesk

## Not there yet

| What | Who has it | Work |
|---|---|---|
| Import from cPanel and Plesk, moving accounts between servers | C P Y | backup branch |
| Backups with mail, DNS and settings; whole accounts; more places, own times, restore from there | C P Y L | backup branch |
| Shared webmail, mail program set-up, certificate per mail domain, spam lists, queue, tracking, limits, relay | C P Y | mail branch |
| Mailing lists, calendars and contacts | C P | mail branch |
| Several users for one database | C P Y | next |
| WordPress care: updates, copies, test copy, sign-in with one click | C P Y | next |
| Watching sites from other places of the world, SMS and phone calls | - | later |
| Own backup places (S3 and others) for resellers and customers | C P Y | backup branch |
| Containers | P Y | later |
| Billing with other programs (Blesta, HostBill) | C P Y | later |
| Site builder, extensions, more languages | C P | later |
