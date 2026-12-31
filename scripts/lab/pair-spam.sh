# pair-spam.sh: the spam folder, the lists, learning and filters. pair.sh reads it. "points8" at the end of a subject
# gives a letter eight points, see pair-setup.sh. Every case has a mailbox of its own, so all letters can go at once.
part "spam: settings"
r=$RANDOM; text="Merhaba, bu mektup bir deneme:$(for _ in $(seq 20); do printf ' kelime%s' $RANDOM; done)"
box_of "$A" ada@bir.test >/dev/null 2>&1
for x in can ece gentle off block allow sort; do box_of "$B" $x@iki.test >/dev/null 2>&1; done
mail_b() { ok "mail $*" "" b gockpit mail "$@" --en; }
write_to() { send "$A" ada@bir.test "$1@iki.test" "$r-$2" "${3:-merhaba}" >/dev/null; }
# lies NAME FOLDER SUBJECT: the letter is in this folder
lies() { late "$1: $3 is in $2" "Subject: $r-$3" in_box "$B" "$1@iki.test" "$2"; }
mail_b spam iki.test --strength normal; mail_b spam can@iki.test --strength ""
mail_b server --grey on
b sh -c "redis-cli --scan --pattern 'rg*' | xargs -r redis-cli del" >/dev/null # strangers of an earlier run
write_to ece "grey points8" "gri liste $r"; late grey-later "Try again later" a postqueue -p
mail_b server --grey off --lists off
ok switches "off" b gockpit mail server --en; ok lists-file "enabled = false" b cat /etc/rspamd/local.d/rbl.conf
mail_b spam gentle@iki.test --strength gentle; mail_b spam off@iki.test --strength off; mail_b spam block@iki.test --block bir.test; mail_b spam allow@iki.test --allow ada@bir.test
mail_b filter sort@iki.test --in subject --has "$r-fatura" --folder "Muhasebe/2026 yılı"; mail_b filter sort@iki.test --in from --has ada@ --forward ece@iki.test; mail_b filter sort@iki.test --in subject --has "$r-reklam" --trash
bad filter-other b gockpit mail filter nobody@iki.test --in from --has x --trash --en
bad filter-loop b gockpit mail filter can@iki.test --in from --has x --forward can@iki.test --en

part "spam: letters"
a postqueue -f
for x in "can|a points4" "can|a points8" "can|certain points30" "gentle|b points8" "off|c points12" "block|d hello" "allow|e points30" "sort|fatura 12" "sort|reklam"; do write_to "${x%%|*}" "${x#*|}" & done; write_to can "ucuz saat" "$text" & wait
lies ece Junk "grey points8"; lies can INBOX "a points4"; lies can Junk "a points8"; lies can INBOX "ucuz saat"
late certain-refused " " a doveadm search -u ada@bir.test text "$r-certain points30"
lies gentle INBOX "b points8"; lies off INBOX "c points12"; lies block Junk "d hello"; lies allow INBOX "e points30"
lies sort "Muhasebe/2026 yılı" "fatura 12"; lies sort Trash reklam; lies ece INBOX reklam
mail_b spam iki.test --strength strict; write_to can "g points4"; lies can Junk "g points4"; mail_b spam iki.test --strength normal
for _ in 1 2 3; do mail_b filter sort@iki.test --remove 1; done

part "spam: learning"
# Moving a letter teaches the filter, for this domain only.
learned() { local n; n=$(b redis-cli hget "RS$2" "learns_$1" | grep -o '[0-9]*'); echo "${n:-0}"; }
imap() { b curl -sk --url "imaps://127.0.0.1/$1" --user "can@iki.test:$P" -X "$2"; }
more() { [ "$(learned "$1" iki.test)" -gt "$2" ] && echo more; }
uid() { b doveadm search -u can@iki.test mailbox "$1" header subject "$r-ucuz" | cut -d' ' -f2; }
before=$(learned spam bir.test)
was=$(learned spam iki.test); imap INBOX "UID MOVE $(uid INBOX) Junk" >/dev/null; late learned-spam more more spam "$was"
was=$(learned ham iki.test); imap Junk "UID MOVE $(uid Junk) INBOX" >/dev/null; late learned-ham more more ham "$was"
if [ "$(learned spam bir.test)" = "$before" ]; then echo "ok   nobody else learned"; else no "bir.test learned from iki.test"; fi
mail_b server --grey on --lists on
