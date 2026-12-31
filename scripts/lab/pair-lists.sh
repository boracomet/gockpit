# pair-lists.sh: mailing lists with people on both servers. pair.sh reads it.
part "lists: joining and writing"
r=$RANDOM
for x in ada@bir.test arsiv@bir.test; do box_of "$A" $x >/dev/null 2>&1; done
for x in can@iki.test yabanci@iki.test; do box_of "$B" $x >/dev/null 2>&1; done
# Each server knows from the DNS how the other one signs, as it would on the internet.
key_of() { docker exec "$1" gockpit mail records $2 --json | tr -d '\n' | grep -o '"v=DKIM1[^"]*"' | head -1 | tr -d '"'; }
a gockpit dns set iki.test panel._domainkey TXT "$(key_of "$B" iki.test)" --en >/dev/null; b gockpit dns set bir.test panel._domainkey TXT "$(key_of "$A" bir.test)" --en >/dev/null
for x in "$A iki.test" "$B bir.test"; do docker exec ${x% *} gockpit dns set ${x#* } _dmarc TXT "v=DMARC1; p=quarantine" --en >/dev/null; late "key of ${x#* }" DKIM1 docker exec ${x% *} dig +short @127.0.0.1 TXT panel._domainkey.${x#* }; done
for l in haber sohbet; do a gockpit mail unlist $l@bir.test --yes --en >/dev/null 2>&1; done
ok list-news "The list is ready" a gockpit mail list haber@bir.test --title "Kahve haberleri" --owners ada@bir.test --news --en
a gockpit mail list sohbet@bir.test --title Sohbet --owners ada@bir.test --talk --tag on --en >/dev/null
ok list-shown "sohbet@bir.test" a gockpit mail lists bir.test --en
people() { a gockpit mail people "$1@bir.test" --en; }
# asked SERVER ADDRESS: the number of the newest question to somebody
asked() { in_box "$1" "$2" | grep -o '^Subject: Please confirm.*' | grep -o '[0-9a-f]\{32\}' | tail -1; }
ok join-asks "" send "$B" can@iki.test sohbet-join@bir.test katil; late join-question "Please confirm: Sohbet" in_box "$B" can@iki.test
bad join-not-yet sh -c "docker exec $A gockpit mail people sohbet@bir.test --en | grep can@iki.test"
ok join-answer "" send "$B" can@iki.test sohbet-confirm@bir.test "Re: Please confirm: Sohbet [$(asked "$B" can@iki.test)]"; late joined can@iki.test people sohbet; late welcome "Welcome to the list" in_box "$B" can@iki.test
a gockpit mail people sohbet@bir.test --add ada@bir.test --en >/dev/null
ok talk "" send "$B" can@iki.test sohbet@bir.test "$r-selam"; late talk-here "Subject: [Sohbet] $r-selam" in_box "$A" ada@bir.test; late talk-there "Subject: [Sohbet] $r-selam" in_box "$B" can@iki.test
ok talk-from "(Sohbet)\" <sohbet@bir.test>" a sh -c "doveadm fetch -u ada@bir.test hdr mailbox INBOX | grep '^From:.*Sohbet' | tail -1"
ok talk-signed "dmarc=pass" b sh -c "doveadm fetch -u can@iki.test hdr header Subject '$r-selam' | tr -d '\n'"
bad talk-hides a sh -c "doveadm fetch -u ada@bir.test hdr header Subject '$r-selam' | grep -v '^From\|for <' | grep can@iki.test"

part "lists: who may not"
ok stranger "" send "$B" yabanci@iki.test sohbet@bir.test "$r-reklam"; late stranger-told "Your letter did not go out" in_box "$B" yabanci@iki.test
ok news-only "" send "$B" can@iki.test haber@bir.test "$r-reklam2"; late news-told "Your letter did not go out" in_box "$B" can@iki.test
n=$(asked "$B" can@iki.test)
# A letter in the name of somebody else, from a place that is not theirs. Greylisting would let it wait.
a gockpit mail server --grey off --en >/dev/null
b sh -c "printf 'From: can@iki.test\nTo: sohbet@bir.test\nSubject: $r-sahte\n\nx\n' | curl -s --url smtp://$ipA:25/panel.bir.test --mail-from sahte@bir.test --mail-rcpt sohbet@bir.test -T -"
a gockpit mail server --grey on --en >/dev/null
q=; for i in $(seq 20); do q=$(asked "$B" can@iki.test); [ -n "$q" ] && [ "$q" != "$n" ] && break; sleep 1; done
[ -n "$q" ] && [ "$q" != "$n" ] && echo "ok   forged-asks" || no "forged-asks: nobody was asked"
bad forged-stays a sh -c "doveadm fetch -u ada@bir.test hdr all | grep '$r-sahte'"
ok forged-yes "" send "$B" can@iki.test sohbet-confirm@bir.test "Re: [$q]"; late forged-goes "$r-sahte" in_box "$A" ada@bir.test
bad list-not-readable a su -s /bin/sh nobody -c "ls /var/lib/gockpit-lists/bir.test"

part "lists: news, limits and letters that come back"
a gockpit mail people haber@bir.test --add ada@bir.test,arsiv@bir.test,can@iki.test,yok$r@iki.test --en >/dev/null
a gockpit mail server --per-list 3 --en >/dev/null; a gockpit mail list haber@bir.test --title "Kahve haberleri" --en >/dev/null
ok news "" send "$A" ada@bir.test haber@bir.test "$r-haber"; late news-waits "may write to 3" a gockpit mail queue --en; bad news-not-half b sh -c "doveadm fetch -u can@iki.test hdr all | grep '$r-haber'"
a gockpit mail server --per-list 0 --en >/dev/null; a gockpit mail queue send --en >/dev/null
late news-later "Subject: $r-haber" in_box "$B" can@iki.test; late news-here "Subject: $r-haber" in_box "$A" arsiv@bir.test; is news-once 1 a sh -c "doveadm fetch -u arsiv@bir.test hdr all | grep -c 'Subject: $r-haber'"
late news-came-back '"bad": 1' a gockpit mail people haber@bir.test --json
ok leave "" send "$B" can@iki.test sohbet-leave@bir.test ayril; late left "You have left the list" in_box "$B" can@iki.test
bad left-really sh -c "docker exec $A gockpit mail people sohbet@bir.test --en | grep can@iki.test"
ok unlist "" a gockpit mail unlist haber@bir.test --yes --en; bad unlist-files a test -e /var/lib/gockpit-lists/bir.test/haber; ok others-kept "" a test -e /var/lib/gockpit-lists/bir.test/sohbet
bad unlist-closed send "$A" ada@bir.test haber@bir.test "$r-tot"
