# pair-ways.sh: out over another server, mailboxes elsewhere, a spare server, copies of everything, bringing a mailbox over,
# many mailboxes from a list, and emptying one. pair.sh reads it.
part "ways: settings"
r=$RANDOM
# The first server has to believe the certificates of the second one, as it would believe those of Let's Encrypt.
docker exec "$B" curl -sk https://localhost:15000/roots/0 | docker exec -i "$A" sh -c 'cat > /usr/local/share/ca-certificates/lab-other.crt; update-ca-certificates >/dev/null 2>&1; systemctl restart gockpit-engine postfix'
late engine-is-back "bir.test" a gockpit mail --en
for d in uc.test dis.test yedek.test; do for x in "$A" "$B"; do docker exec "$x" gockpit mail add $d --en >/dev/null 2>&1; done; done
for d in dis.test yedek.test; do a bash /root/lab/pair-names.sh $d "$ipB" >/dev/null 2>&1; done
a gockpit dns set yedek.test @ MX panel.bir.test --prio 20 --en >/dev/null 2>&1
for x in satis@uc.test ali@dis.test; do box_of "$A" $x >/dev/null 2>&1; done
for x in satis@uc.test ali@dis.test veli@yedek.test ayse@yedek.test eski@iki.test can@iki.test; do box_of "$B" $x >/dev/null 2>&1; done
for x in ada@bir.test yavas@bir.test arsiv@bir.test yeni@bir.test; do box_of "$A" $x >/dev/null 2>&1; done

part "out over another server"
bad out-wrong-password a gockpit mail out uc.test --host mail.iki.test --user satis@uc.test --password falsch-falsch --en
ok out-says-why "does not take this user name or password" a sh -c "gockpit mail out uc.test --host mail.iki.test --user satis@uc.test --password falsch-falsch --en 2>&1; true"
let_in
ok out-other-name "proves another name" a sh -c "gockpit mail out uc.test --host panel.iki.test --user satis@uc.test --password $P --en 2>&1; true"
for p in 465 587; do
	ok "out over $p" "It works" a gockpit mail out uc.test --host mail.iki.test --port $p --user satis@uc.test --password $P --en
	ok "send over $p" "" send "$A" satis@uc.test can@iki.test "$r-ueber$p"; late "arrived over $p" "Subject: $r-ueber$p" in_box "$B" can@iki.test
done
ok out-signed-in "satis@uc.test" b gockpit mail sending --en; ok out-shown "mail.iki.test:587" a gockpit mail out uc.test --en
ok others-straight "" send "$A" ada@bir.test can@iki.test "$r-gerade"; late others-arrived "Subject: $r-gerade" in_box "$B" can@iki.test
bad others-not-over b sh -c "gockpit mail sending --en | grep ada@bir.test"
bad key-hidden a su -s /bin/sh nobody -c "cat /etc/postfix/panel/out_keys"; ok key-mode "600" a stat -c %a /etc/postfix/panel/out_keys
ok out-off "straight" a gockpit mail out uc.test --off --en
ok whole-server "It works" a gockpit mail out --host mail.iki.test --user satis@uc.test --password $P --en
ok whole-send "" send "$A" satis@uc.test can@iki.test "$r-ganz"; late whole-arrived "Subject: $r-ganz" in_box "$B" can@iki.test
ok whole-off "straight" a gockpit mail out --off --en; is no-key-left 0 a sh -c "wc -c < /etc/postfix/panel/out_keys"

part "mailboxes elsewhere, and a spare server"
ok here-first "" send "$A" ada@bir.test ali@dis.test "$r-hier"; late here-arrived "Subject: $r-hier" in_box "$A" ali@dis.test
ok elsewhere "Saved" a gockpit mail where dis.test elsewhere --en
ok there "" send "$A" ada@bir.test ali@dis.test "$r-dort"; late there-arrived "Subject: $r-dort" in_box "$B" ali@dis.test
bad not-here a sh -c "doveadm fetch -u ali@dis.test hdr mailbox INBOX | grep '$r-dort'"
# from RECEIVER SUBJECT: a letter from the second server to port 25 of the first one, like any mail server brings it
from() { b sh -c "printf 'From: can@iki.test\nTo: $1\nSubject: $2\nMessage-ID: <$RANDOM$RANDOM@iki.test>\n\nx\n' | curl -s --url smtp://$ipA:25/panel.iki.test --mail-from ${3:-can@iki.test} --mail-rcpt $1 -T -"; }
bad closed-before from veli@baska-yer.test "$r-zu"
ok spare "Saved" a gockpit mail where yedek.test spare --en
ok spare-takes "" from veli@yedek.test "$r-yedek1"; late spare-passes-on "Subject: $r-yedek1" in_box "$B" veli@yedek.test
bad spare-asks from yok$r@yedek.test "$r-yok"
b systemctl stop postfix
ok spare-waits "" from ayse@yedek.test "$r-yedek2"; late spare-queue "ayse@yedek.test" a gockpit mail queue --en
b systemctl start postfix; sleep 1; a gockpit mail queue send --en >/dev/null; late spare-later "Subject: $r-yedek2" in_box "$B" ayse@yedek.test
ok spare-named "Saved" a gockpit mail where yedek.test spare --main panel.iki.test --en
ok spare-named-takes "" from veli@yedek.test "$r-yedek3"; late spare-named-on "Subject: $r-yedek3" in_box "$B" veli@yedek.test
for d in dis.test yedek.test; do a gockpit mail where $d here --en >/dev/null; done

part "a copy of everything"
arsiv() { in_box "$A" arsiv@bir.test; }
ok copy-on "Saved" a gockpit mail copy bir.test arsiv@bir.test --en
ok copy-out "" send "$A" ada@bir.test can@iki.test "$r-kopya1"; late copy-of-out "Subject: $r-kopya1" arsiv
ok copy-in "" send "$B" can@iki.test ada@bir.test "$r-kopya2"; late copy-of-in "Subject: $r-kopya2" arsiv
ok copy-inside "" send "$A" ada@bir.test yavas@bir.test "$r-kopya3"; late copy-of-inside "Subject: $r-kopya3" arsiv
a gockpit sites add site.bir.test --static --en >/dev/null 2>&1; read -r n own <<<"$(facts site.bir.test)"
ok copy-site "" php "$own" "$n" ada@bir.test can@iki.test "$r-kopya4"; late copy-of-site "Subject: $r-kopya4" arsiv; ok copy-site-trace "site.bir.test" a gockpit mail trace can@iki.test --en
a gockpit mail server --grey off --en >/dev/null; sleep 4; from satis@uc.test "$r-sahte" sahte@bir.test >/dev/null; late forged-there "Subject: $r-sahte" a doveadm fetch -u satis@uc.test hdr all; a gockpit mail server --grey on --en >/dev/null
bad copy-not-forged a sh -c "doveadm fetch -u arsiv@bir.test hdr all | grep '$r-sahte'"
is copy-once 1 a sh -c "doveadm fetch -u arsiv@bir.test hdr all | grep -c 'Subject: $r-kopya3'"
a gockpit mail copy bir.test off --en >/dev/null
ok copy-off "" send "$A" ada@bir.test yavas@bir.test "$r-kopya5"; late copy-off-arrived "Subject: $r-kopya5" in_box "$A" yavas@bir.test
bad no-more-copies a sh -c "doveadm fetch -u arsiv@bir.test hdr all | grep '$r-kopya5'"

part "bringing a mailbox over"
put() { b sh -c "doveadm mailbox create -u eski@iki.test '$1' 2>/dev/null; printf 'From: x@iki.test\nTo: eski@iki.test\nSubject: $r-$2\nMessage-ID: <$r-$2@iki.test>\n\nx\n' | doveadm save -u eski@iki.test -m '$1'"; }
for i in 1 2 3; do put INBOX brief$i; done; put Projeler/2025 projekt; put "Müşteri işleri" musteri; put Sent gesendet; put Trash weg
b doveadm flags add -u eski@iki.test '\Seen \Flagged' mailbox INBOX header Subject "$r-brief2" >/dev/null 2>&1
fetch() { a gockpit mail fetch yeni@bir.test --host mail.iki.test --user eski@iki.test --en "$@" 2>&1; }
bad fetch-wrong-password fetch --password falsch-falsch
let_in
all=$(b sh -c "doveadm search -u eski@iki.test not mailbox Trash not mailbox Junk | wc -l")
ok fetch "$all letters came over" fetch --password $P; ok fetch-again "0 letters came over, $all were here" fetch --password $P
new() { a doveadm fetch -u yeni@bir.test "${2:-hdr}" mailbox "$1"; }
ok fetch-inbox "$r-brief3" new INBOX; ok fetch-below "$r-projekt" new Projeler/2025; ok fetch-turkish "$r-musteri" new "Müşteri işleri"; ok fetch-sent "$r-gesendet" new Sent; bad fetch-no-trash sh -c "docker exec $A doveadm fetch -u yeni@bir.test hdr all | grep $r-weg"
ok fetch-flags 'Flagged' a doveadm fetch -u yeni@bir.test flags mailbox INBOX header Subject "$r-brief2"
ok fetch-there-untouched "$r-brief1" in_box "$B" eski@iki.test
a gockpit accounts add musteri@bir.test --role customer --name Musteri --account musteri --en >/dev/null 2>&1
a gockpit mail add musteri-posta.test --as musteri@bir.test --en >/dev/null 2>&1; a gockpit mail box bilgi@musteri-posta.test --password $P --as musteri@bir.test --en >/dev/null 2>&1
ok fetch-not-inside "not on the internet" a sh -c "gockpit mail fetch bilgi@musteri-posta.test --host mail.iki.test --user eski@iki.test --password $P --as musteri@bir.test --en 2>&1; true"
ok out-not-inside "not on the internet" a sh -c "gockpit mail out musteri-posta.test --host mail.iki.test --user satis@uc.test --password $P --as musteri@bir.test --en 2>&1; true"

part "a list of mailboxes, and emptying one"
list=$(printf 'adres;parola;kota\nliste%s-1;Liste-Parola-2026;512\nliste%s-2@bir.test\n' $r $r | docker exec -i "$A" gockpit mail import bir.test - --en)
ok list "liste$r-2@bir.test" echo "$list"; pw=$(sed -n "s/.*liste$r-2@bir.test: //p" <<<"$list")
ok list-sign-in "" a curl -sk --url imaps://127.0.0.1 --user "liste$r-1@bir.test:Liste-Parola-2026"; ok list-made-up "" a curl -sk --url imaps://127.0.0.1 --user "liste$r-2@bir.test:$pw"
bad list-twice sh -c "printf 'ada\n' | docker exec -i $A gockpit mail import bir.test - --en"
a sh -c "printf 'Subject: $r-spam\n\nx\n' | doveadm save -u yeni@bir.test -m Junk"
bad empty-asks a gockpit mail empty yeni@bir.test --en; ok empty-spam "gone" a gockpit mail empty yeni@bir.test --yes --en
count() { a sh -c "doveadm search -u yeni@bir.test $1 | wc -l"; }
is empty-junk 0 count "mailbox Junk"; ok empty-inbox-stays "$r-brief1" new INBOX
ok empty-old "gone" a gockpit mail empty yeni@bir.test --older 30 --yes --en; ok empty-new-stays "$r-brief1" new INBOX
ok empty-all "gone" a gockpit mail empty yeni@bir.test --all --yes --en; is empty-nothing 0 count all
