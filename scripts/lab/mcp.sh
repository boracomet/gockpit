#!/bin/bash
# mcp.sh: an AI program with an app password works on a real server, and gets no further than the person it works for.
. "$(dirname "$0")/lib.sh"; L=/tmp/mcp.log
ready
if ! g sites | grep -q php.lab.test; then g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null; g sites add php.lab.test --php 8.3 --user ali@lab.test >$L 2>&1 || no "a site: $(tail -c 300 $L)"; fi
if ! g sites | grep -q veli.lab.test; then g accounts add veli@lab.test --role customer --name Veli --account veli >/dev/null; g sites add veli.lab.test --static --user veli@lab.test >$L 2>&1 || no "another site: $(tail -c 300 $L)"; fi
g software | grep -q 'mariadb .*ready' || g software install mariadb >$L 2>&1 || no "mariadb: $(tail -c 300 $L)"
pass() { g ai add "$@" --json | grep -o 'gp_[A-Za-z0-9]*' | head -1; }
A=$(pass Yardimci --change --as ali@lab.test); B=$(pass Bakan --as ali@lab.test); R=$(pass Yonetici)
[ -n "$A" ] && [ -n "$B" ] && [ -n "$R" ] || no "no app password"
say() { curl -sk -m 60 https://127.0.0.1:8443/mcp -H "Authorization: Bearer $1" -H 'Content-Type: application/json' -d "$2"; }
# t PASSWORD TOOL ARGUMENTS: what the AI reads
t() { say "$1" '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"'"$2"'","arguments":'"${3:-{\}}"'}}'; }
# yes NAME TEXT…: the tool works and says TEXT; bad: it is refused, and TEXT is nowhere
yes() { local n=$1 w=$2 o; shift 2; o=$(t "$@"); if grep -q '"isError":false' <<<"$o" && grep -qF -- "$w" <<<"$o"; then echo "ok   $n"; else no "$n: want '$w', got: $(head -c 500 <<<"$o")"; fi; }
bad() { local n=$1 w=$2 o; shift 2; o=$(t "$@"); if grep -q '"isError":true\|"error":' <<<"$o" && ! grep -qF -- "$w" <<<"$o"; then echo "ok   $n"; else no "$n: $(head -c 500 <<<"$o")"; fi; }
is() { [ "$2" = "$3" ] && echo "ok   $1" || no "$1: want '$2', got '$(head -c 300 <<<"$3")'"; }
F=sites/php.lab.test/public
yes "sees its site" php.lab.test $A list_sites
o=$(t $A list_sites); grep -q veli.lab.test <<<"$o" && no "sees another customer's site" || echo "ok   sees no other site"
yes "writes a file" '\"ok\":true' $A write_file '{"path":"'$F'/yapay.php","text":"<?php echo \"yazan \", get_current_user(); trigger_error(\"yapay-hata\");"}'
is "the file runs" "yazan ali" "$(curl -sk --resolve php.lab.test:443:127.0.0.1 https://php.lab.test/yapay.php | head -c 9)"
yes "reads it" get_current_user $A read_file '{"path":"'$F'/yapay.php"}'
yes "finds the mistake in the log" yapay-hata $A site_logs '{"site":"php.lab.test","which":"app"}'
yes "runs a command as the customer" 'uid=' $A run_command '{"site":"php.lab.test","command":"id"}'
o=$(t $A run_command '{"site":"php.lab.test","command":"id -un; cat /home/veli/sites/veli.lab.test/public/index.html; cat /etc/gockpit/* /var/lib/gockpit/*"}'); grep -q 'ali' <<<"$o" && ! grep -qi 'veli.lab.test</\|SQLite' <<<"$o" && echo "ok   and stays in its place" || no "command: $(head -c 500 <<<"$o")"
yes "makes a database" password $A make_database '{"name":"yapay","site":"php.lab.test"}'
D=$(t $A list_databases | grep -o 'ali_yapay' | head -1); is "the database has a name" ali_yapay "$D"
yes "fills it" '\"ok\":true' $A query_database '{"database":"ali_yapay","sql":"CREATE TABLE kus (ad VARCHAR(20)); INSERT INTO kus VALUES (\"serce\")"}'
yes "reads a table" serce $A show_database '{"database":"ali_yapay","table":"kus"}'
yes "makes a rule" '\"ok\":true' $A add_address_rule '{"site":"php.lab.test","how":"same","path":"/yapay-eski","code":301,"to":"/yapay.php"}'
sleep 2; is "the rule works" "301 https://php.lab.test/yapay.php" "$(curl -sk -o /dev/null -w '%{http_code} %{redirect_url}' --resolve php.lab.test:443:127.0.0.1 https://php.lab.test/yapay-eski)"
yes "makes a backup and waits for it" '\"state\":\"done\"' $A make_backup '{"site":"php.lab.test"}'
for p in ../../../etc/shadow /etc/shadow ../veli/sites/veli.lab.test/public/index.html sites/../../veli/sites; do bad "does not read $p" root: $A read_file '{"path":"'$p'"}'; done
bad "no files of others" veli.lab $A list_files '{"path":"sites","account":"veli@lab.test"}'
bad "no site of others" '\"dir\"' $A show_site '{"site":"veli.lab.test"}'
bad "nothing of the server" '\"rules\"' $A show_security
bad "no page of the server" '\"rules\"' $A read_page '{"path":"/security"}'
bad "deletes nothing without the name" '\"ok\":true' $A remove_database '{"database":"ali_yapay","confirm":"evet"}'
yes "the one that looks can look" php.lab.test $B overview
bad "and not write" '\"ok\":true' $B write_file '{"path":"'$F'/yapay.php","text":"x"}'
bad "and not delete" '\"ok\":true' $B remove_site '{"site":"php.lab.test","confirm":"php.lab.test"}'
yes "the administrator sees the server" nginx $R show_server '{"server":1}'
yes "and all sites" veli.lab.test $R list_sites
o=$(printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}' '{"jsonrpc":"2.0","method":"notifications/initialized"}' '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_sites"}}' | g mcp --look); is "over the terminal: two answers" 2 "$(grep -c jsonrpc <<<"$o")"; grep -q veli.lab.test <<<"$o" && echo "ok   over the terminal: sees the sites" || no "terminal: $(head -c 400 <<<"$o")"
g api GET /activity | grep -q Yardimci && echo "ok   the activity names it" || no "the activity does not name the program"
o=$(curl -sk -o /dev/null -w '%{http_code}' https://127.0.0.1:8443/account/tokens -H "Authorization: Bearer $A" -H 'Content-Type: application/json' -d '{"name":"daha"}'); is "makes no new passwords" 409 "$o"
yes "tidies up" '\"ok\":true' $A remove_database '{"database":"ali_yapay","confirm":"ali_yapay"}'
yes "tidies up files" '\"ok\":true' $A remove_files '{"paths":["'$F'/yapay.php"]}'
g sites address php.lab.test clear >/dev/null 2>&1
for n in $(g ai --as ali@lab.test | awk '/Yardimci|Bakan/{print $1}'); do g ai remove $n --as ali@lab.test >/dev/null; done; for n in $(g ai | awk '/Yonetici/{print $1}'); do g ai remove $n >/dev/null; done
is "a removed program is out" 401 "$(curl -sk -o /dev/null -w '%{http_code}' https://127.0.0.1:8443/mcp -H "Authorization: Bearer $A" -d '{"jsonrpc":"2.0","id":1,"method":"ping"}')"
[ -s $fails ] && { echo; echo "$(wc -l < $fails) wrong"; exit 1; }; echo "all good"
