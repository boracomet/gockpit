# pair-lib.sh: helpers for what is tried between the two servers; $A has bir.test, $B has iki.test.
. scripts/lab/lib.sh
a() { docker exec "$A" "$@"; }
b() { docker exec "$B" "$@"; }
P=Kutu-Parola-2026x; T=$(date +%s)
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
# send SERVER FROM TO SUBJECT [TEXT|-v]: sends like a mail program, signed in at the server; -v shows what the server said
send() { docker exec -i "$1" curl -sk $([ "${5:-}" = -v ] && echo -v) --ssl-reqd --url smtp://127.0.0.1:587 --user "$2:$P" --mail-from "$2" --mail-rcpt "$3" -T - 2>&1 <<<"$(printf 'From: %s\nTo: %s\nSubject: %s\nMessage-ID: <%s@%s>\n\n%s\n' "$2" "$3" "$4" "$RANDOM$RANDOM" "${2#*@}" "${5:-merhaba}")"; }
# in_box SERVER ADDRESS [FOLDER]: the headers of a folder
in_box() { docker exec "$1" doveadm fetch -u "$2" hdr mailbox "${3:-INBOX}"; }
box_of() { docker exec "$1" gockpit mail box "$2" --password $P --en; }
# let_in: wrong passwords belong to the tries here, and who has too many of them within ten minutes is locked out for an hour
let_in() { a gockpit firewall unban "$ipB" --en >/dev/null 2>&1; b gockpit firewall unban "$ipA" --en >/dev/null 2>&1; }
# facts DOMAIN: number and account of a website on the first server
facts() { a gockpit sites --json | tr -d ' \n' | sed 's/{"id":/\n&/g' | grep "\"domain\":\"$1\"" | sed 's/^{"id":\([0-9]*\),.*"account":"\([^"]*\)".*/\1 \2/'; }
# php USER SITE FROM TO SUBJECT: like mail() in PHP
php() { a su -s /bin/sh "$1" -c "printf 'From: $3\nTo: $4\nSubject: $5\n\nmerhaba $RANDOM\n' | /usr/local/bin/gockpit sendmail --site=$2 -t -i"; }
# is NAME VALUE COMMAND...: the answer is exactly this
is() { local n=$1 w=$2 o; shift 2; o=$("$@" 2>&1); [ "$(tr -d ' \n' <<<"$o")" = "$w" ] && echo "ok   $n" || no "$n: want '$w', got: $(tail -c 300 <<<"$o")"; }
