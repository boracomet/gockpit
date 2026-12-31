# pair-check.sh: what is tried between the two servers. pair.sh reads it; $A has bir.test, $B has iki.test.
. scripts/lab/lib.sh
a() { docker exec "$A" "$@"; }
b() { docker exec "$B" "$@"; }
P=Kutu-Parola-2026x; T=$(date +%s)
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
# mail SERVER FROM TO SUBJECT [TEXT]: sends like a mail program, signed in at the server
send() { docker exec -i "$1" curl -sk --ssl-reqd --url smtp://127.0.0.1:587 --user "$2:$P" --mail-from "$2" --mail-rcpt "$3" -T - 2>&1 <<<"$(printf 'From: %s\nTo: %s\nSubject: %s\nMessage-ID: <%s@%s>\n\n%s\n' "$2" "$3" "$4" "$RANDOM$RANDOM" "${2#*@}" "${5:-merhaba}")"; }
# in_box SERVER ADDRESS [FOLDER]: the headers of a folder
in_box() { docker exec "$1" doveadm fetch -u "$2" hdr mailbox "${3:-INBOX}"; }

part "mailboxes, certificates, names"
ok box-a "" a gockpit mail box ada@bir.test --password $P --en; ok box-b "" b gockpit mail box can@iki.test --password $P --en
ok cert-a "Done." a gockpit mail cert bir.test --en; ok cert-b "Done." b gockpit mail cert iki.test --en
cert() { docker exec "$1" sh -c "echo | openssl s_client -connect 127.0.0.1:$3 -servername $2 ${*:4} 2>/dev/null | openssl x509 -noout -issuer -ext subjectAltName"; }
for x in "$A mail.bir.test" "$B mail.iki.test"; do set -- $x; for p in "993" "995" "465" "25 -starttls smtp" "587 -starttls smtp" "443"; do ok "certificate $2 ${p%% *}" "DNS:$2" cert "$1" "$2" $p; done; done
ok other-name "localhost" cert "$A" panel.lab 993
ok autoconfig "<hostname>mail.iki.test</hostname>" a curl -s "http://autoconfig.iki.test/mail/config-v1.1.xml?emailaddress=can@iki.test"
ok autodiscover "<Server>mail.bir.test</Server>" a curl -sk --resolve autodiscover.bir.test:443:127.0.0.1 -d '<Autodiscover><Request><EMailAddress>ada@bir.test</EMailAddress></Request></Autodiscover>' https://autodiscover.bir.test/autodiscover/autodiscover.xml
ok apple "<string>can@iki.test</string>" a curl -sk "https://webmail.iki.test/apple.mobileconfig?email=can@iki.test"
ok page "mail.iki.test" a curl -sk "https://webmail.iki.test/setup"
ok srv "993 mail.bir.test." a dig +short @127.0.0.1 _imaps._tcp.bir.test SRV

part "sending and receiving"
ok send "" send "$A" ada@bir.test can@iki.test selam; late arrived "Subject: selam" in_box "$B" can@iki.test
ok signed "DKIM-Signature" in_box "$B" can@iki.test
ok answer "" send "$B" can@iki.test ada@bir.test yanit; late answered "Subject: yanit" in_box "$A" ada@bir.test

part "mail in the browser"
for x in "$A" "$B"; do docker cp -q scripts/lab/webmail.sh "$x:/root/webmail.sh"; done
link=$(a gockpit mail open ada@bir.test --en | grep -o 'https://.*')
ok webmail "signed in as ada@bir.test" a bash /root/webmail.sh "$link" can@iki.test tarayicidan
bad ticket-twice a bash /root/webmail.sh "$link"; bad ticket-invented a bash /root/webmail.sh "${link%????}abcd"
late from-webmail "Subject: tarayicidan" in_box "$B" can@iki.test
link=$(b gockpit mail open can@iki.test --en | grep -o 'https://.*'); ok webmail-to-panel "page of can@iki.test" b bash /root/webmail.sh "$link"
day() { a sh -c "doveadm auth test -x rip=$1 ada@bir.test \"\$(tr -d ' \n\t' < /etc/gockpit/state/mail/tickets.json | sed 's/.*ada@bir.test\":{\"password\":\"//; s/\".*//')\""; }
ok ticket-from-here "auth succeeded" day 127.0.0.1; bad ticket-from-outside day 192.0.2.7
ok away "" b gockpit mail away can@iki.test --text "Tatildeyim, donunce yazarim" --subject "Yokum" --until 2099-01-01 --en
ok ask "" send "$A" ada@bir.test can@iki.test orada-misin; late away-answers "Subject: Yokum" in_box "$A" ada@bir.test
ok away-off "" b gockpit mail away can@iki.test --off --en
