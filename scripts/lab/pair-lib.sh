# pair-lib.sh: helpers for what is tried between the two servers; $A has bir.test, $B has iki.test.
. scripts/lab/lib.sh
a() { docker exec "$A" "$@"; }
b() { docker exec "$B" "$@"; }
P=Kutu-Parola-2026x; T=$(date +%s)
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
# mail SERVER FROM TO SUBJECT [TEXT]: sends like a mail program, signed in at the server
send() { docker exec -i "$1" curl -sk --ssl-reqd --url smtp://127.0.0.1:587 --user "$2:$P" --mail-from "$2" --mail-rcpt "$3" -T - 2>&1 <<<"$(printf 'From: %s\nTo: %s\nSubject: %s\nMessage-ID: <%s@%s>\n\n%s\n' "$2" "$3" "$4" "$RANDOM$RANDOM" "${2#*@}" "${5:-merhaba}")"; }
# in_box SERVER ADDRESS [FOLDER]: the headers of a folder
in_box() { docker exec "$1" doveadm fetch -u "$2" hdr mailbox "${3:-INBOX}"; }
box_of() { docker exec "$1" gockpit mail box "$2" --password $P --en; }
