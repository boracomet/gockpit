#!/bin/bash
# apps.sh [NAME…]: the shop of programs on a real server. First everything that can be done with an installed WordPress: older version, update,
# a broken update that comes back, backup, copy, test copy and back, folder, plugins, safety, removal, and one that was there already.
# Then each program named is installed into a site of its own and its page is looked at: apps.sh joomla memos, or apps.sh all.
# QUICK=1 leaves the WordPress part out. SHARE=2/6 takes the second of six parts of the list.
. "$(dirname "$0")/lib.sh"; T=$(date +%s); A=wpa.magaza.test; H=/home/ali/sites
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
ready; g accounts | grep -q ali@lab.test || g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null

g plans set Starter --domains 90 --ram 3G --databases 90 --disk 60G >/dev/null # room for all of them
if [ -n "$GITHUB_TOKEN" ]; then # the machines of GitHub share their addresses, so its lists of releases are often used up there
	for u in gockpit gockpit-engine; do mkdir -p /etc/systemd/system/$u.service.d; (umask 077; printf '[Service]\nEnvironment=GITHUB_TOKEN=%s\n' "$GITHUB_TOKEN" > /etc/systemd/system/$u.service.d/github.conf); done
	systemctl daemon-reload; systemctl restart gockpit-engine gockpit; late restarted 200 curl -sk -o /dev/null -w '%{http_code}' -L https://127.0.0.1:8443/
fi

if [ -z "$QUICK" ]; then
wpc() { sudo -u ali env PATH="$PATH:/usr/local/bin" wp --path=$H/$1 "${@:2}" 2>/dev/null; }
runs() { g run $A "wp --path=public $1" | sed '1d;/^●/d'; }
last() { g apps show $1 | awk '$1=="backup"{print $2; exit}'; }

for x in $A $(g sites | grep -o "[a-z0-9-]*\.$A") wpk.lab.test eskiwp.lab.test; do g sites remove $x --yes --files --databases >/dev/null 2>&1; done # of a run before

part "a WordPress that is not the newest"
OLD=$(curl -s https://api.wordpress.org/core/stable-check/1.0/ | tr ',' '\n' | grep insecure | tail -1 | cut -d'"' -f2); echo "older version: $OLD"
ok shop-search woocommerce g apps shop shop; ok shop-tr "Mağaza" gockpit apps shop --tr
ok add Done. g apps add wordpress $A --user ali@lab.test --title "Kahve & Çay" --admin ali --email ali@example.com --language tr --release "$OLD"
late page "Kahve &amp; Çay" page $A; ok old-version "$OLD" g apps show $A; ok turkish tr_TR runs "option get WPLANG"
ok newer-seen "is out" g apps
bad twice g apps add wordpress $A --user ali@lab.test
bad stranger-app g apps add doesnotexist x.magaza.test --user ali@lab.test

part update
runs "post create --post_title=Merhaba-yazi --post_status=publish" >/dev/null
ok update Done. g apps update $A; ok updated "WordPress" g apps show $A; g apps show $A | grep -q "WordPress $OLD" && no "it still has the old version"
ok update-kept-post Merhaba-yazi runs "post list --field=post_title"; ok backup-of-update "$OLD" g apps show $A
# Something in the site that breaks as soon as WordPress is another version than now: the panel has to bring the old state back.
ok back-old Done. g apps restore $A "$(last $A)" --yes; ok is-old "WordPress $OLD" g apps show $A
mkdir -p $H/$A/public/wp-content/mu-plugins; echo "<?php if (\$GLOBALS['wp_version'] !== '$OLD' && PHP_SAPI !== 'cli') { http_response_code(500); exit('bozuk'); }" > $H/$A/public/wp-content/mu-plugins/kir.php; chown -R ali: $H/$A/public/wp-content/mu-plugins
if o=$(g apps update $A 2>&1); then no "a broken update went through"; else echo "ok   broken update is noticed"; fi
ok came-back "WordPress $OLD" g apps show $A; ok came-back-page "Kahve &amp; Çay" page $A
rm -r $H/$A/public/wp-content/mu-plugins; ok update-again Done. g apps update $A; ok auto Saved g apps auto $A small

part "sign in and password"
L=$(g apps open $A); echo "$L" | grep -q "^https://$A/panel-login-" || no "no link: $L"
curl -sk -c /tmp/jar -o /dev/null --resolve $A:443:127.0.0.1 "$L"; ok signed-in 200 curl -sk -b /tmp/jar -o /dev/null -w '%{http_code}' --resolve $A:443:127.0.0.1 https://$A/wp-admin/
ok link-once 404 code $A "${L#https://$A}"
ok password "Password" g apps password $A --password Yeni-parola-123; ok password-works 1 runs "eval 'echo (int) !is_wp_error(wp_authenticate(\"ali\", \"Yeni-parola-123\"));'"

part "plugins and themes"
ok plugin-search classic-editor g apps plugins $A search classic editor
ok plugin-add Done. g apps plugins $A add https://wordpress.org/plugins/classic-editor/; ok plugin-there classic-editor g apps plugins $A
bad plugin-elsewhere g apps plugins $A add https://evil.example/plugins/x/; bad plugin-name g apps plugins $A add '../x'
ok plugin-off Done. g apps plugins $A off classic-editor; ok plugin-gone Done. g apps plugins $A remove classic-editor; g apps plugins $A | grep -q classic-editor && no "the plugin is still there"
ok theme-add Done. g apps plugins $A add astra --theme; ok theme astra runs "option get stylesheet"

part safety
echo x > $H/$A/public/yedek.sql; echo '// kotu' >> $H/$A/public/wp-includes/load.php; chown ali: $H/$A/public/yedek.sql
S=$(g apps safety $A); for w in "yedek.sql" "wp-includes/load.php" "could run as a program"; do grep -qF "$w" <<<"$S" && echo "ok   safety sees $w" || no "safety does not see $w: $S"; done
ok fix "" g apps safety $A fix all; tail -1 $H/$A/public/wp-includes/load.php | grep -q kotu && no "the changed file was not put back"
mkdir -p $H/$A/public/wp-content/uploads; echo '<?php echo "calisti";' > $H/$A/public/wp-content/uploads/kotu.php; sleep 1 # nginx takes a moment to change over
ok uploads-shut 403 code $A /wp-content/uploads/kotu.php; ok xmlrpc-shut 403 code $A /xmlrpc.php
rm $H/$A/public/yedek.sql $H/$A/public/wp-content/uploads/kotu.php
ok maintenance "" g apps mode $A maintenance on; ok maintenance-page 503 code $A /; ok maintenance-off "" g apps mode $A maintenance off; ok open-again 200 code $A /
ok debug "" g apps mode $A debug on; runs "eval 'trigger_error(\"deneme-hatasi\", E_USER_WARNING);'" >/dev/null; ok debug-log deneme-hatasi g apps log $A; ok debug-off "" g apps mode $A debug off

part "copies"
ok copy Done. g apps copy $A wpk.magaza.test; late copy-page "Kahve &amp; Çay" page wpk.magaza.test; page wpk.magaza.test | grep -q "//$A" && no "the copy still leads to the first one"
ok test-copy Done. g apps copy $A deneme.$A --test; late test-page "Kahve &amp; Çay" page deneme.$A; ok test-hidden noindex page deneme.$A
g run deneme.$A "wp --path=public option update blogname Yeni-ad" >/dev/null; ok test-changed Yeni-ad page deneme.$A; ok live-not-changed "Kahve &amp; Çay" page $A
bad live-asks g apps live deneme.$A; ok live Done. g apps live deneme.$A --yes; late live-page Yeni-ad page $A; page $A | grep -q "deneme.$A" && no "the live site leads to the test copy"; page $A | grep -q noindex && no "the live site is hidden from search engines"

part "backup and folder"
ok backup Done. g apps backup $A; B=$(last $A); echo bozuk > $H/$A/public/index.php; ok restore Done. g apps restore $A "$B" --yes; ok restored Yeni-ad page $A
ok folder Done. g apps add wordpress $A/blog --title Blogum; late folder-page Blogum page $A /blog/; ok first-still-there Yeni-ad page $A
ok folder-post Done. g apps backup $A/blog; ok folder-link 200 code $A "/blog/wp-login.php"
ok beside Done. g apps add dokuwiki $A/wiki --title Bilgi; late wiki-page Bilgi page $A /wiki/doku.php; ok wiki-shut 403 code $A /wiki/conf/local.php
bad folder-twice g apps add wordpress $A/blog; bad folder-out g apps add wordpress "$A/../x"
ok folder-update Done. g apps update $A; ok folder-lives Blogum page $A /blog/

part "one that was there"
g sites add eskiwp.magaza.test --app wordpress --user ali@lab.test --title Eskiden >/dev/null; I=$(sqlite3 /var/lib/gockpit/panel.db "select a.id from apps a join sites s on s.id=a.site where s.domain='eskiwp.magaza.test'")
sqlite3 /var/lib/gockpit/panel.db "delete from apps where id=$I"; g apps | grep -q eskiwp && no "it is still in the list"
ok find eskiwp.magaza.test g apps find; ok found eskiwp.magaza.test g apps; ok found-backup Done. g apps backup eskiwp.magaza.test

part removal
bad remove-asks g apps remove $A/blog; D=$(g databases | grep -c ali_); ok remove "" g apps remove $A/blog --yes; [ -e $H/$A/public/blog ] && no "the folder is still there"; [ "$(g databases | grep -c ali_)" = $((D-1)) ] || no "its database is still there"
ok others-live Yeni-ad page $A; ok wiki-lives Bilgi page $A /wiki/doku.php
fi

part programs
[ "$1" = all ] && set -- $(g apps shop --json | python3 -c 'import json,sys; print(*[a["name"] for a in json.load(sys.stdin)])')
[ -n "$SHARE" ] && set -- $(printf "%s\n" "$@" | awk -v k="${SHARE%/*}" -v n="${SHARE#*/}" 'NR % n == k % n')
for n; do
	d=$n.magaza.test; t=$(date +%s); o=$(timeout 900 gockpit apps add $n $d --user ali@lab.test --title "Kahve & Co" --email ali@example.com --en 2>&1) || { no "$n: $(tail -c 600 <<<"$o")"; continue; }
	for i in $(seq 25); do c=$(curl -sk -m 25 -o /tmp/p-$n -w '%{http_code}' -L --resolve $d:443:127.0.0.1 https://$d/); [ "$c" = 200 ] && break; sleep 1; done
	[ "$c" = 200 ] && echo "ok   $n, $(( $(date +%s)-t )) s: $(grep -oi '<title[^>]*>[^<]*' /tmp/p-$n | head -1 | cut -d'>' -f2 | cut -c1-80)" || no "$n answers $c"
done

part done
if [ -s $fails ]; then echo; echo "$(wc -l < $fails) not as it should be:"; cat $fails; exit 1; fi
