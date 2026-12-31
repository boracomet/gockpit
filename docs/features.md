# What Gockpit has, and what it does not have yet

Compared on 31 December 2026 with the documentation of cPanel & WHM (C), Plesk Obsidian (P), CyberPanel (Y) and CloudPanel (L).
The letters say who has it; they rest on public documentation, not on a test of those panels.

## Ready

- Sites: PHP 5.6 to 8.6 with ionCube, Node.js, Python, Go, Ruby, Java, static files, reverse proxy; 13 programs to install, WordPress first
- nginx, Apache, OpenLiteSpeed, LiteSpeed Enterprise (not tested, it needs a licence); one alone, or a different one for each site
- Certificates from Let's Encrypt, wildcards, own certificates; own names, aliases, redirects, suspend page
- Redirects for a page, a folder or a whole name, one main address, password for a site or a folder, hotlink protection, own error pages, robots, free PHP settings and extensions per site
- Who gets in, per site: only some countries or everybody but some, rules by address, country, page, kind of request and robot, read from the top as in a firewall, ready ones for WordPress, and a try-out for any visitor (not with LiteSpeed Enterprise in front)
- Blocked addresses, request limit, ModSecurity with the OWASP rules, page cache
- Git with key and webhook, files, FTP, SFTP, SSH keys, command line per package, scheduled tasks, logs, statistics
- MariaDB and PostgreSQL with a table view, SQL, import and export
- Mail: mailboxes, forwards, catch-all, replies, DKIM, SPF, DMARC, spam filter. DNS: zones, DNSSEC, own name servers
- Backups of whole accounts: sites and settings, databases, mail, DNS with its keys, scheduled tasks, FTP, certificates, limits; back as a whole or as one site, database, mailbox, zone, folder or file, also after the account was deleted
- Backups on this server, S3, SFTP and WebDAV, encrypted before they leave; own times and numbers per customer; only what changed travels; a failed copy is shown and tried again
- Own backup places for resellers and customers, as many as their package allows: S3 and what speaks S3 (Backblaze B2 too), SFTP, WebDAV, Google Cloud, Azure, with own times and numbers. A place can be shared with those below; they see its name, never its address or keys. Nobody but the administrator can name an address inside the server or its network. Google Cloud and Azure were not tried against the real services yet
- A backup of the panel itself, locked with a password, and `gockpit restore` on a new server
- Administrator, reseller, customer; packages; limits for processor, memory, processes, disk space, disk operations (IOPS) and disk speed; every site in its own sandbox
- Two-step sign-in, sessions, tokens, activity log, firewall with a minute to change your mind, lock-out of password guessers
- Messages by e-mail (full disk, certificates, a server or service that is away, sign-in from a new place), forgotten password, invitations
- Updates of the system by hand or, for security, every night; the panel is updated from a file and goes back by itself when the new one does not start
- Several servers under one panel, JSON for every page, command line, terminal view, layouts arranged like cPanel and Plesk

## Not there yet

| What | Who has it | Work |
|---|---|---|
| Import from cPanel and Plesk, moving accounts between servers | C P Y | backup branch |
| Shared webmail, mail program set-up, certificate per mail domain, spam lists, queue, tracking, limits, relay | C P Y | mail branch |
| Mailing lists, calendars and contacts | C P | mail branch |
| MySQL, MongoDB, phpMyAdmin/Adminer, several database users, private Redis | C P Y L | databases branch |
| WordPress care: updates, copies, test copy, sign-in with one click | C P Y | next |
| Team users with roles | C P Y L | next |
| Traffic limit and history | C P Y | next |
| Terminal in the browser | C P | next |
| Monitoring with history and warnings, repair tools, security advice | C P Y L | next |
| DNS: template, more kinds, import, second server, Cloudflare | C P Y | next |
| Own name and logo for resellers, feature lists, own limits per customer | C P | next |
| Signed releases that the panel fetches itself | C P Y L | next |
| Resellers sign in at their own address; passkeys, sign-in with Google | C P | next |
| Watching every site, messages to Telegram, Slack or an address of your own | P L | next |
| A tool that finds and repairs what is wrong with the server | C P | next |
| Translate .htaccess for nginx and OpenLiteSpeed, and a form that writes such rules | - | next |
| Take over settings of an existing nginx or Apache server | - | next |
| HTTP/3, smaller pictures (WebP, AVIF) on the way out | P L | next |
| Containers | P Y | later |
| Virus scan | C P Y | later |
| API description, billing (WHMCS) | C P Y | later |
| Site builder, extensions, more languages | C P | later |
