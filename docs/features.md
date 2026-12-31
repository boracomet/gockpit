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
- HTTP/3 with Nginx (where the system's package has it: Debian 13 and newer, not Debian 12) and LiteSpeed, a switch for the server and one per site. Apache has none, and the page says so. A site that opens only through Cloudflare does not listen to it with Nginx. LiteSpeed has one port for all: a site that is switched off is no longer announced, but answers whoever insists, by the same rules
- Smaller pictures: browsers that know AVIF or WebP get a small copy of a JPEG or PNG, made in the background by the customer's own user within the limits of the package. The copies count as disk space, go with the original, stay out of backups and archives and are made anew after a restore; the page says how much they save. Not for sites that hand out their files themselves, not for visitors through Cloudflare, not for pictures above 40 megapixels; with LiteSpeed not for pictures a rule in .htaccess could touch (not tested with LiteSpeed Enterprise)
- Git with key and webhook, files, FTP, SFTP, SSH keys, command line per package, scheduled tasks, logs, statistics
- MariaDB and PostgreSQL with a table view, SQL, import and export
- Mail: mailboxes, forwards, catch-all, replies, DKIM, SPF, DMARC, spam filter. DNS: zones, DNSSEC, own name servers
- Backups of whole accounts: sites and settings, databases, mail, DNS with its keys, scheduled tasks, FTP, certificates, limits; back as a whole or as one site, database, mailbox, zone, folder or file, also after the account was deleted. The link to Cloudflare and the own backup places are not in it
- Backups on this server, S3, SFTP and WebDAV, encrypted before they leave; own times and numbers per customer; only what changed travels; a failed copy is shown and tried again
- Own backup places for resellers and customers, as many as their package allows: S3 and what speaks S3 (Backblaze B2 too), SFTP, WebDAV, Google Cloud, Azure, with own times and numbers. A place can be shared with those below; they see its name, never its address or keys. Nobody but the administrator can name an address inside the server or its network. Google Cloud and Azure were not tried against the real services yet
- A backup of the panel itself, locked with a password, and `gockpit restore` on a new server. Everybody signs in again there, programs need new app passwords, and its VPN is made anew. A program with an app password cannot get at this backup
- Moving an account to another server of the same panel, with files, databases and mail; the site is away only for the last short copy, the old server passes visitors and mail on until its copy is deleted, and the customer reads what to change where the DNS is looked after elsewhere
- Import from cPanel, Plesk and CyberPanel archives: sites, databases, mailboxes with mail and most passwords, DNS, scheduled tasks, FTP; from CloudPanel and anything else the files over SFTP or FTP and an SQL dump. It shows first what was found and what cannot come along; then it goes into an account that is there, or a new customer is made from it. Archives are read by a program of its own with little memory and no rights, so a prepared one cannot harm the server. Built after the public documentation; no archive of a real panel was tried yet
- Administrator, reseller, customer; packages; limits for processor, memory, processes, disk space, disk operations (IOPS) and disk speed; every site in its own sandbox: it sees neither the files, settings, logs and programs of other customers nor those of the other sites of the same customer. A customer with a command line reads all their own sites, and sees the names of programs of others in the list of processes
- Traffic a month as a limit: counted from the logs of the web server, letters at 80 and 100 %, the websites pause or stay open as the package says, twelve months to look back
- Resellers have addresses of their own for the panel, with own certificate, name and logo; only they and their customers sign in there; the administrator adds them or lets the reseller do it
- Sign-in with passkeys and with Google (each reseller with an own Google client; not tried with the real Google yet), two-step sign-in with an app or a passkey, recovery codes; passkeys and Google need the name of the panel, so not at its address in the VPN; the second step can be a duty for staff, for everybody or for the customers of a reseller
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
| Shared webmail, mail program set-up, certificate per mail domain, spam lists, queue, tracking, limits, relay | C P Y | mail branch |
| Mailing lists, calendars and contacts | C P | mail branch |
| MySQL, MongoDB, phpMyAdmin/Adminer, several database users, private Redis | C P Y L | databases branch |
| WordPress care: updates, copies, test copy, sign-in with one click | C P Y | next |
| Team users with roles | C P Y L | next |
| Terminal in the browser | C P | next |
| Watching sites from other places of the world, SMS and phone calls | - | later |
| DNS: template, more kinds, import, second server | C P Y | next |
| Feature lists, own limits per customer | C P | next |
| Containers | P Y | later |
| Billing with other programs (Blesta, HostBill) | C P Y | later |
| Site builder, extensions, more languages | C P | later |
