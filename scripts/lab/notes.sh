# notes.sh fill|look NAME|event NAME|has NAME|spoil|gone: what the mailbox info@evim.test keeps beside its letters: a calendar, a contact, a mailing list, and
# a contact and a signature in webmail. Runs inside a lab server, for backup.sh and move.sh.
. "$(dirname "$0")/lib.sh"
AT=${AT:-127.0.0.1}
dav() { local m=$1 p=$2; shift 2; curl -sk -m 25 -w '\n%{http_code}\n' --resolve "webmail.evim.test:443:$AT" -X "$m" -u "info@evim.test:Kutu-Parola-2026x" "$@" "https://webmail.evim.test/dav/$p"; }
CAL=; [ -e /opt/gockpit/dav/now ] && CAL=calendars/info@evim.test/calendar || echo "     no calendars: they need PHP 8.2 or newer"
[ -e /opt/gockpit/webmail/now ] || { echo "     no webmail here: it could not be downloaded"; WEB=no; }
cube() { [ "$WEB" ] && return; runuser -u gockpit-webmail -- php -d open_basedir= -r '$d = new PDO("sqlite:/var/lib/gockpit-webmail/webmail.db", null, null, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION, PDO::ATTR_TIMEOUT => 20]); foreach ($d->query($argv[1]) as $r) echo $r[0], "\n";' "$1"; }
ME="(select user_id from users where username = 'info@evim.test')"
event() { printf 'BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:%s\r\nDTSTAMP:20270101T100000Z\r\nDTSTART:20270105T100000Z\r\nSUMMARY:%s\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n' "$1" "$2" > /tmp/note.ics; dav PUT "$CAL/$1.ics" -T /tmp/note.ics; }
case $1 in
fill)
	[ $CAL ] && { late note-calendar 201 event n1 Toplanti; printf 'BEGIN:VCARD\r\nVERSION:3.0\r\nUID:k1\r\nFN:Can\r\nEND:VCARD\r\n' > /tmp/note.vcf; ok note-contact 201 dav PUT addressbooks/info@evim.test/contacts/k1.vcf -T /tmp/note.vcf; }
	ok note-webmail "signed in as info@evim.test" bash "$(dirname "$0")/webmail.sh" "$(g mail open info@evim.test | grep -o 'https://.*')"
	ok note-rows "" cube "insert into contacts (user_id, name, email) values ($ME, 'Zeynep', 'z@else.test')"; ok note-signature "" cube "update identities set signature = 'Sevgiler, Ada' where user_id = $ME"
	ok note-list "" g mail list haber@evim.test --title Haberler --owners info@evim.test --news; ok note-people "2 new" g mail people haber@evim.test --add bir@else.test,iki@else.test
	ok note-filter "" g mail filter info@evim.test --in subject --has Fatura --folder Muhasebe; ok note-spam "" g mail spam info@evim.test --block kotu.test ;;
event) event "$2" "$2" ;;
has) dav GET "$CAL/$2.ics" ;;
look)
	[ $CAL ] && { late "$2-calendar" Toplanti dav GET "$CAL/n1.ics"; ok "$2-contact" FN:Can dav GET addressbooks/info@evim.test/contacts/k1.vcf; ok "$2-calendar-owner" gockpit-webmail stat -c %U /var/lib/gockpit-webmail/dav/evim.test/info.db; ok "$2-calendar-write" "20" event n3 Yeni; }
	ok "$2-webmail" "Zeynep" cube "select name from contacts where user_id = $ME"; ok "$2-signature" "Sevgiler, Ada" cube "select signature from identities where user_id = $ME"
	[ "$(cube "select count(*) from contacts where user_id = $ME")" = 1 ] || no "$2: the contacts of webmail are there twice"
	ok "$2-people" iki@else.test cat /var/lib/gockpit-lists/evim.test/haber/members.json; ok "$2-people-owner" gockpit-lists stat -c %U /var/lib/gockpit-lists/evim.test/haber/members.json
	ok "$2-people-join" "$2@else.test" sh -c "echo '{\"address\":\"haber@evim.test\",\"add\":[\"$2@else.test\"]}' | runuser -u gockpit-lists -- gockpit list-people"
	ok "$2-filter" Muhasebe grep -rh Muhasebe /etc/dovecot/panel/evim.test; ok "$2-spam" kotu.test grep -rh kotu.test /etc/dovecot/panel/evim.test ;;
spoil)
	[ $CAL ] && { dav DELETE "$CAL/n1.ics" >/dev/null; ok spoilt-calendar 404 dav GET "$CAL/n1.ics"; }
	cube "delete from contacts where user_id = $ME"; ok spoilt-people "●" g mail people haber@evim.test --remove iki@else.test ;;
gone)
	bad gone-calendar test -e /var/lib/gockpit-webmail/dav/evim.test; bad gone-list test -e /var/lib/gockpit-lists/evim.test; [ "$(cube "select count(*) from users where username like '%@evim.test'")" = 0 ] && echo "ok   gone-webmail" || no "webmail still knows a mailbox that is gone" ;;
esac
