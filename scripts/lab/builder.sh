#!/bin/bash
# builder.sh: a website made in the site builder, on a real server: what visitors get, and what they must not get.
. "$(dirname "$0")/lib.sh"; D=kurulan.test; L=/tmp/builder.log
ready
id ali >/dev/null 2>&1 || g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null 2>&1
g sites | grep -q $D || g sites add $D --static --user ali@lab.test >$L 2>&1 || { no "$D: $(tail -c 300 $L)"; exit 1; }
P=/home/ali/sites/$D/public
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
[ -s $fails ] && { echo; echo "NOT GOOD:"; cat $fails; exit 1; }; echo "all good"
