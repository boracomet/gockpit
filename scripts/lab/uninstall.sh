#!/bin/bash
# uninstall.sh: on a server that check.sh has not used. Makes websites and a mailbox, takes the panel away, restarts
# everything, sends letters, and sets the panel up again on what was left. Containers need: up.sh NAME IMAGE -v NAME-home:/home
cd "$(dirname "$0")" || exit 1
. ./lib.sh; : > $fails; ready; R=imaj.lab.test:5443
g plans set Starter --domains 20 --apps on >/dev/null; g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null
for p in mail node-24; do ok "install $p" Done. g software install $p; done
mkdir -p /tmp/imaj; cp crate-program /tmp/imaj/crate-registry; grep -q imaj.lab /etc/hosts || echo "127.0.0.1 imaj.lab.test" >> /etc/hosts
(cd /tmp/imaj && setsid ./crate-registry registry /tmp/imaj >log 2>&1 &); sleep 3; cp /tmp/imaj/imaj.crt /usr/local/share/ca-certificates/; update-ca-certificates >/dev/null 2>&1
curl -s --cacert /tmp/imaj/imaj.crt "https://$R/lab?name=site/app:1&to=v1" >/dev/null
ok php Done. g sites add php.lab.test --php 8.3 --user ali@lab.test; ok plain Done. g sites add st.lab.test --static --user ali@lab.test
ok node Done. g sites add node.lab.test --node 24 --user ali@lab.test; ok crate Done. g sites add kutu.lab.test --image $R/site/app:1 --user ali@lab.test
g mail add lab.test >/dev/null; ok box Saved g mail box info@lab.test --password Kutu-Parola-2026x
echo '<?php echo mail("info@lab.test", $_GET["s"], "hallo") ? "sent" : "no";' > /home/ali/sites/php.lab.test/public/m.php; echo plain-page > /home/ali/sites/st.lab.test/public/a.txt
chown ali: /home/ali/sites/php.lab.test/public/m.php /home/ali/sites/st.lab.test/public/a.txt
part() { echo "== $1"; }
letter() { grep -rlq "Subject: $1" /var/vmail/lab.test/info && echo here; }
outside() { python3 -c "import smtplib; s=smtplib.SMTP('127.0.0.1',25,timeout=30); s.ehlo('a.lab.test'); s.sendmail('x@other.test',['info@lab.test'],'Subject: $1\n\nhallo\n'); print('taken')"; }
all() {
	late $1-plain plain-page page st.lab.test /a.txt; late $1-node 200 code node.lab.test /; late $1-crate "version 1" page kutu.lab.test /
	late $1-php sent page php.lab.test "/m.php?s=$1-php"; late $1-php-letter here letter $1-php; ok $1-outside taken outside $1-out; late $1-outside-letter here letter $1-out
	ok $1-box "auth succeeded" doveadm auth test info@lab.test Kutu-Parola-2026x
}
part before; all before
part "without the panel"; ok no "Type the word yes" sh -c 'echo no | gockpit uninstall --en'; ok still active systemctl is-active gockpit
ok gone "stays, too" sh -c 'echo yes | gockpit uninstall --en'; ok panel-off inactive sh -c 'systemctl is-active gockpit; true'; ok engine-off inactive sh -c 'systemctl is-active gockpit-engine; true'
systemctl restart gockpit-site-1 gockpit-site-3 gockpit-site-4 nginx postfix dovecot; all after
part "and back"; ok again "https://" /usr/local/bin/gockpit setup --en; ready; ok sites kutu.lab.test g sites; ok customer ali@lab.test g accounts; all back
ok new-site Done. g sites add yeni.deneme.test --static --user ali@lab.test
echo; cat $fails; [ ! -s $fails ]
