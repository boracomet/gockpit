# lib.sh: small helpers for the checks inside a lab server
fails=${fails:-/tmp/fails}; [ -f $fails ] || : > $fails
g() { gockpit "$@" --en; }
no() { echo "BAD  $1"; tr '\r\n' '  ' <<<"$1" >> $fails; echo >> $fails; }
# ok NAME TEXT COMMAND...: the answer of the command has to contain the text; with an empty text it only has to succeed
ok() { local n=$1 w=$2 o e; shift 2; o=$("$@" 2>&1); e=$?; if [ -z "$w" ] && [ $e != 0 ]; then no "$n failed: $(tail -c 400 <<<"$o")"; elif grep -qF -- "$w" <<<"$o"; then echo "ok   $n"; else no "$n: want '$w', got: $(sed 's/<[^>]*>//g' <<<"$o" | tail -c 400)"; fi; }
# bad NAME COMMAND...: the command has to be refused
bad() { local n=$1 o; shift; if o=$("$@" 2>&1); then no "$n went through: $(tail -c 200 <<<"$o")"; else echo "ok   $n is refused"; fi; }
# late NAME TEXT COMMAND...: like ok, but it may take up to 20 seconds
late() { local n=$1 w=$2 o i; shift 2; for i in $(seq 20); do o=$("$@" 2>&1); grep -qF -- "$w" <<<"$o" && { echo "ok   $n"; return; }; sleep 1; done; no "$n: want '$w', got: $(tail -c 400 <<<"$o")"; }
page() { curl -sk -m 25 --resolve "$1:443:127.0.0.1" --resolve "$1:80:127.0.0.1" "https://$1${2:-/}" -L; }
code() { curl -sk -m 25 -o /dev/null -w '%{http_code}' --resolve "$1:443:127.0.0.1" "https://$1$2"; }
# ready: sets the panel up on a server that does not have it yet
ready() { [ -f /root/setup.txt ] || gockpit setup --en --email admin@lab.test --name Bora > /root/setup.txt 2>&1 || { cat /root/setup.txt; exit 1; }; }
