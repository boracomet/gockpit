# pair-limits.sh: how much may be sent, who is stopped, whose address may be used, and what happened to a letter. pair.sh
# reads it.
part "limits: settings"
r=$RANDOM
box_of "$B" can@iki.test >/dev/null 2>&1; for x in ada hizli yavas; do box_of "$A" $x@bir.test >/dev/null 2>&1; done
mail_a() { ok "mail $*" "" a gockpit mail "$@" --en; }
a gockpit mail release hizli@bir.test >/dev/null 2>&1 # of an earlier run
mail_a server --per-box 60 --per-domain 400 --per-site 5; ok per-box "60" a gockpit mail server --en
mail_a limit yavas@bir.test 3
# A website of its owner and one of another customer
a gockpit accounts add musteri@bir.test --role customer --name Musteri --account musteri --en >/dev/null 2>&1
a gockpit sites add site.bir.test --static --en >/dev/null 2>&1; a gockpit sites add musteri.test --static --user musteri@bir.test --en >/dev/null 2>&1
facts() { a gockpit sites --json | tr -d ' \n' | sed 's/{"id":/\n&/g' | grep "\"domain\":\"$1\"" | sed 's/^{"id":\([0-9]*\),.*"account":"\([^"]*\)".*/\1 \2/'; }
read -r n own <<<"$(facts site.bir.test)"; read -r m other <<<"$(facts musteri.test)"
echo "     $own has website $n, $other has $m"
# php USER SITE FROM TO SUBJECT: like mail() in PHP
php() { a su -s /bin/sh "$1" -c "printf 'From: $3\nTo: $4\nSubject: $5\n\nmerhaba $RANDOM\n' | /usr/local/bin/gockpit sendmail --site=$2 -t -i"; }

part "limits: sending"
for i in 1 2 3; do ok "slow $i" "" send "$A" yavas@bir.test can@iki.test "$r-yavas$i"; done
ok slow-limit "This mailbox may write to 3 receivers an hour" send "$A" yavas@bir.test can@iki.test "$r-yavas4" -v
# Many receivers at once. The addresses with a plus belong to the mailbox before it.
many() { a sh -c "printf 'From: hizli@bir.test\nSubject: $r-cok\n\nx\n' | curl -sk --ssl-reqd --url smtp://127.0.0.1:587 --user hizli@bir.test:$P --mail-from hizli@bir.test $(for i in $(seq "$1"); do printf -- '--mail-rcpt ada+%s@bir.test ' "$i"; done) -T -"; }
ok fast-first "" many 55; bad fast-too-much many 10
ok fast-stopped "stopped" a gockpit mail sending --en; if [ "$(a gockpit mail sending --en | grep -c stopped)" = 1 ]; then echo "ok   nobody else is stopped"; else no "others are stopped too"; fi; ok fast-held "Sending is held" send "$A" hizli@bir.test can@iki.test "$r-hizli" -v
ok others-go-on "" send "$A" ada@bir.test can@iki.test "$r-baska"
mail_a release hizli@bir.test; ok fast-again "" send "$A" hizli@bir.test can@iki.test "$r-hizli"
for i in 1 2 3 4 5; do ok "site $i" "" php "$own" "$n" ada@bir.test can@iki.test "$r-site$i"; done
bad site-limit php "$own" "$n" ada@bir.test can@iki.test "$r-site6"; ok site-counted "site.bir.test" a gockpit mail sending --en
bad site-of-others php "$other" "$n" ada@bir.test can@iki.test "$r-yabanci"; bad below-others php "$other" "$m" x@alt.bir.test can@iki.test "$r-yabanci"
ok own-address "" php "$other" "$n" x@baska.test ada@bir.test "$r-kendi"; ok counted-for-itself "account" a gockpit mail sending --en
bad past-the-door a su -s /bin/sh "$other" -c "printf 'Subject: x\n\nx\n' | /usr/sbin/sendmail -f ada@bir.test can@iki.test"
ok below-the-door "" a su -s /bin/sh "$other" -c "printf 'From: x@baska.test\nSubject: $r-kabuk\n\nx\n' | PATH=/usr/local/bin:/usr/bin:/bin sendmail -t -oi ada@bir.test"
bad past-the-address a sh -c "su -s /bin/sh $other -c \"curl -sf --url smtp://\$(hostname -i | cut -d' ' -f1):25 --mail-from can@bir.test --mail-rcpt ada@bir.test -T /etc/hostname\""
bad no-sender a su -s /bin/sh "$other" -c "curl -s --url smtp://127.0.0.1:25 --mail-from '' --mail-rcpt can@iki.test -T /etc/hostname"

part "what happened to a letter"
trace() { local at=$1; shift; docker exec "$at" gockpit mail trace "$@" --en; }
late trace-sent "the other mail server took it" trace "$A" yavas@bir.test; ok trace-refused "may write to 3 receivers" trace "$A" yavas@bir.test
ok trace-inbox "arrived in the inbox" trace "$B" yavas@bir.test; ok trace-site "sent by the website site.bir.test" trace "$A" can@iki.test
ok trace-nobody "" trace "$A" "yok-$r@bir.test"; bad trace-odd trace "$A" 'x;reboot'
mail_a server --per-box 0 --per-domain 0 --per-site 0; mail_a limit yavas@bir.test 0
