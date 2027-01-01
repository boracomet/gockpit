#!/bin/bash
# builder.sh: a website made in the site builder, on a real server: what visitors get, and what they must not get.
. "$(dirname "$0")/lib.sh"; D=kurulan.test; L=/tmp/builder.log
ready
id ali >/dev/null 2>&1 || g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null 2>&1
g sites | grep -q $D || g sites add $D --static --user ali@lab.test >$L 2>&1 || { no "$D: $(tail -c 300 $L)"; exit 1; }
P=/home/ali/sites/$D/public
rm -rf /home/ali/sites/$D/.builder.json /home/ali/sites/$D/.messages $P/*.html $P/style.css $P/send.php # of the last time this ran
ok "the beginnings" restaurant g sites build $D
ok "begin" Ready g sites build $D --start restaurant --name "Kahve & Kek"
[ -e $P/menu.html ] && no "visitors see it before it is online" || echo "ok   nothing is online yet"
ok "online" online g sites build $D --publish
late "the first page" 'Kahve &amp; Kek' page $D /
ok "the second page" 'class="list"' page $D /menu.html
ok "its colours" '--accent' page $D /style.css
[ "$(stat -c %U:%a $P/menu.html)" = ali:644 ] && echo "ok   the files belong to the customer" || no "the files: $(stat -c %U:%a $P/menu.html)"
[ "$(code $D /.builder.json)" = 200 ] && no "the draft can be read from outside" || echo "ok   the draft stays inside"
bad "a second beginning" g sites build $D --start soon
g sites build $D --json > /tmp/site.json; sed -i 's/Kahve & Kek/Tek Sayfa/;s/Kahve \\u0026 Kek/Tek Sayfa/' /tmp/site.json
ok "the same website from a file" online g sites build $D --from /tmp/site.json --publish
late "its new name" 'Tek Sayfa' page $D /
echo '<h1>elle</h1>' > $P/index.html; chown ali: $P/index.html
bad "over a page made by hand" g sites build $D --publish
ok "the page made by hand is still there" elle cat $P/index.html
ok "online after all" online g sites build $D --publish --replace
# The draft lies in the folder of the customer and may be anything, a link to somebody else's file too.
mv /home/ali/sites/$D/.builder.json /tmp/draft.json; ln -s /etc/shadow /home/ali/sites/$D/.builder.json; chown -h ali: /home/ali/sites/$D/.builder.json
if g sites build $D 2>&1 | grep -q 'root:'; then no "a link shows a file of the server"; else echo "ok   a link leads nowhere"; fi
bad "online through a link" g sites build $D --publish
rm /home/ali/sites/$D/.builder.json; echo '{"name":"x","pages":[{"title":"<script>","parts":[]}],"written":["../../../veli/x.html"]}' > /home/ali/sites/$D/.builder.json; chown ali: /home/ali/sites/$D/.builder.json
ok "a hostile draft" online g sites build $D --publish
page $D / | grep -q '<script' && no "a script got through" || echo "ok   no script gets through"
# A form: the words of a visitor go into a file, and nobody outside can read it.
echo '{"name":"Form","lang":"en","pages":[{"title":"Start","parts":[{"kind":"form","title":"Write","to":"info@lab.test","items":[{"title":"Phone"}]}]}]}' > /tmp/form.json
if [ "$(g sites show $D --json | grep -c '"kind": "static"')" != 0 ]; then bad "a form without PHP" g sites build $D --from /tmp/form.json --publish; ok "PHP" "" g sites build $D --forms; fi
ok "the form" online g sites build $D --from /tmp/form.json --publish
post() { curl -sk -m 25 -o /dev/null -w '%{http_code} %{redirect_url}' --resolve "$D:443:127.0.0.1" -H "Origin: ${O:-https://$D}" --data-urlencode form=index-1 --data-urlencode "name=Ada Yılmaz" --data-urlencode "email=${E:-ada@lab.test}" --data-urlencode "message=Merhaba dünya" --data-urlencode ask1=555 "https://$D/send.php"; }
late "a message" '#sent-1' post
E=nobody ok "without an address" '#wrong-1' post
O=https://evil.test ok "from another website" 403 post
ok "it is in the panel" 'Ada Yılmaz' g sites messages $D
ok "with all of it" '555' g sites messages $D --json
N=$(ls /home/ali/sites/$D/.messages | head -1)
case $(code $D /.messages/$N) in 403|404) echo "ok   nobody outside reads it";; *) no "a message can be read from outside: $(code $D /.messages/$N)";; esac
curl -sk --resolve "$D:443:127.0.0.1" "https://$D/send.php" | grep -q 'info@lab' && no "the program shows its text" || echo "ok   the program does not show its text"
for i in 1 2 3 4; do post >/dev/null; done; ok "a flood is held back" '#later-1' post
for f in /home/ali/sites/$D/.messages/[0-9]*; do f=${f##*/}; g sites messages $D --remove ${f%.json} >/dev/null; done
[ -z "$(ls /home/ali/sites/$D/.messages)" ] && echo "ok   deleted" || no "messages stay"
# A small shop: the server counts, whatever the browser says.
echo '{"name":"Shop","lang":"en","pages":[{"title":"Start","parts":[{"kind":"shop","title":"Order","carry":"5 €","free":"20 €","items":[{"title":"Bread","price":"3.50 €","stock":"3"},{"title":"Cake","price":"12 €"}]}]}]}' > /tmp/shop.json
ok "the shop" online g sites build $D --from /tmp/shop.json --publish
buy() { curl -sk -m 25 -o /dev/null -w '%{redirect_url}' --resolve "$D:443:127.0.0.1" --data-urlencode form=index-1 --data-urlencode name=Ada --data-urlencode email=ada@lab.test --data-urlencode phone=555 --data-urlencode "count1=$1" --data-urlencode count2=1 --data-urlencode total=1 "https://$D/send.php"; }
late "an order" '#sent-1' buy 2
ok "less than nothing" '#wrong-1' buy -2
ok "more than there are" '#short-1' buy 2
ok "one is left" 'Bread: 1 left' g sites build $D
ok "the last one" '#sent-1' buy 1
ok "sold out" '#good-index-1-1 .buy label' page $D '/send.php?stock'
ok "the sum, with delivery" '24.00 €' g sites messages $D --json
for f in /home/ali/sites/$D/.messages/[0-9]*; do f=${f##*/}; g sites messages $D --remove ${f%.json} >/dev/null; done
g sites build $D --from /tmp/site.json --publish >/dev/null; [ -e $P/send.php ] && no "the program stays without a form" || echo "ok   without a form the program goes"
[ -s $fails ] && { echo; echo "NOT GOOD:"; cat $fails; exit 1; }; echo "all good"
