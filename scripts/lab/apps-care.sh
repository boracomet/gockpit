#!/bin/bash
# apps-care.sh NAME…: everything the panel can do with programs other than WordPress. Each one is installed in the release before the newest
# one, updated, gets a new password, a copy at another address, a backup that comes back, and goes away again without a trace.
# The rows of the releases come from  go run ./scripts/lab/releases -old arm64  and  -sql arm64  as /root/old.sql and /root/new.sql.
# OLD_name=1.2.3 names the older release of a program whose maker keeps no list.
# BASE=postgresql uses that database for the programs that leave the choice.
. "$(dirname "$0")/lib.sh"; command -v sqlite3 >/dev/null || { apt-get update -qq; apt-get install -y -qq sqlite3; } >/dev/null 2>&1
g plans set Starter --domains 60 --ram 3G --databases 60 >/dev/null # room for all of them
DB=/var/lib/gockpit/panel.db; H=/home/ali/sites; SHOP=$(g apps shop --json)
can() { python3 -c 'import json,sys; a=[a for a in json.load(sys.stdin) if a["name"]==sys.argv[1]][0]; sys.exit(not a.get(sys.argv[2]))' "$1" "$2" <<<"$SHOP"; }
known() { grep "'$1[/']" /root/$2.sql | sqlite3 -cmd '.timeout 20000' $DB; }
opens() { for i in $(seq 40); do c=$(curl -sk -m 25 -o /tmp/care-$1 -w '%{http_code}' -L --resolve $1:443:127.0.0.1 https://$1/); [ "$c" = 200 ] && return; sleep 1; done; false; }
say() { echo "ok   $n: $1"; }
# kept SITE PASSWORD looks whether what the program keeps belongs to this password and not to something else.
kept() {
	{ for x in $(sqlite3 -cmd '.timeout 20000' $DB "select d.name from apps a join sites s on s.id=a.site join databases d on d.id=a.db where s.domain='$1' and d.engine='mariadb'"); do mariadb-dump --skip-extended-insert $x; done
		find $H/$1 -type f \( -name '*.db*' -o -name '*.sqlite*' -o -name '*.yaml' -o -name '*.json' -o -name 'users.auth.php' \) ! -path '*/node_modules/*' ! -path '*/vendor/*' -size -20M -exec cat {} +; } | P=$2 php -d memory_limit=2G -r '
	preg_match_all("~[$]2[aby][$]\d\d[$][./A-Za-z0-9]{53}|[$]argon2id?[$]v=\d+[$]m=\d+,t=\d+,p=\d+[$][A-Za-z0-9+/]+[$][A-Za-z0-9+/]{43}|[$]6[$](?:rounds=\d+[$])?[./A-Za-z0-9]{1,16}[$][./A-Za-z0-9]{86}~", stream_get_contents(STDIN), $m);
	$all = array_unique($m[0]); $p = getenv("P");
	foreach ($all as $h) { $h = strtr($h, ["\$2b\$" => "\$2y\$"]); foreach ([$p, md5($p), base64_encode(hash_hmac("sha384", $p, "wp-sha384", true))] as $w) { if (password_verify($w, $h)) { exit(0); } } }
	exit($all ? 1 : 2);'
	case $? in 0) ;; 2) echo "     $n: keeps passwords in a way this script does not know" ;; *) no "$n: what it keeps does not belong to the password $2" ;; esac
}
# Somebody else on the server watches the list of processes. Our own commands carry the passwords too, so those are left out.
SPY=$(mktemp); chmod 666 "$SPY"; printf '%s\n' Kurulum-parola-9z Yeni-parola-123x > "$SPY.words"
setpriv --reuid nobody --clear-groups python3 -I - "$SPY" $$ <<'END' &
import os, re, sys, time
seen, f = set(), open(sys.argv[1], "a")
while os.path.exists("/proc/" + sys.argv[2]):
    for p in os.listdir("/proc"):
        if p.isdigit():
            try: l = open(f"/proc/{p}/cmdline").read().replace("\0", " ")
            except OSError: continue
            if l not in seen and not re.match(r"(timeout \d+ )?(\S*/)?gockpit |bash ", l): seen.add(l); f.write(l + "\n"); f.flush()
    time.sleep(0.05)
END
for n; do
	t=$(date +%s); d=care-$n.magaza.test; k=kopya-$n.magaza.test; v=OLD_$n; run=(timeout 900 gockpit apps)
	for x in $d $k; do g sites remove $x --yes --files --databases >/dev/null 2>&1; done
	rel=()
	if [ -n "${!v}" ]; then rel=(--release "${!v}"); elif grep -q "'$n[/']" /root/old.sql; then known $n old; else known $n new; echo "     $n: no older release"; fi
	o=$("${run[@]}" add $n $d --user ali@lab.test --title "Kahve & Co" --email ali@example.com --password Kurulum-parola-9z ${BASE:+--db $BASE} "${rel[@]}" --en 2>&1) || { no "$n: old release: $(tail -c 500 <<<"$o")"; known $n new; continue; }
	known $n new; opens $d && say "installed: $(g apps show $d | sed -n "s/^program *//p")" || { no "$n: old release answers $c"; continue; }
	can $n login && kept $d Kurulum-parola-9z
	# What the customer put beside the program has to outlive the update.
	mine=(); for x in $H/$d $H/$d/public; do [ -d $x ] && { mkdir $x/kendi; echo mine | tee $x/kendi-dosyam.txt > $x/kendi/index.html; chown -R ali: $x/kendi $x/kendi-dosyam.txt; mine+=($x/kendi-dosyam.txt $x/kendi/index.html); }; done
	if ! can $n fixed && ! can $n itself; then
		o=$("${run[@]}" update $d --en 2>&1) && say "update: $(grep '→' <<<"$o" | tail -1)" || no "$n: update: $(tail -c 500 <<<"$o")"
		opens $d || no "$n: answers $c after the update"
		for x in "${mine[@]}"; do [ -f $x ] || no "$n: the update took $x"; done
	fi
	if can $n reset; then o=$("${run[@]}" password $d --password Yeni-parola-123x --en 2>&1) && say password || no "$n: password: $(tail -c 400 <<<"$o")"; kept $d Yeni-parola-123x; fi
	if [ -n "$SHORT" ]; then for x in $d $k; do g sites remove $x --yes --files --databases >/dev/null 2>&1; done; echo "     $n: $(( $(date +%s) - t )) s"; continue; fi
	if can $n enter; then o=$("${run[@]}" open $d --en 2>&1) && grep -q "^https://$d" <<<"$o" && say "sign-in" || no "$n: sign-in: $(tail -c 400 <<<"$o")"; fi
	if can $n copies; then
		if o=$("${run[@]}" copy $d $k --en 2>&1); then opens $k && say copy || no "$n: the copy answers $c"; grep -q "//$d" /tmp/care-$k && no "$n: the copy still leads to the first one"; else no "$n: copy: $(tail -c 500 <<<"$o")"; fi
	fi
	o=$("${run[@]}" backup $d --en 2>&1) || no "$n: backup: $(tail -c 300 <<<"$o")"
	b=$(g apps show $d | awk '$1=="backup"{print $2; exit}')
	o=$("${run[@]}" restore $d "$b" --yes --en 2>&1) && opens $d && say "backup and restore" || no "$n: restore: $c $(tail -c 300 <<<"$o")"
	names=$(sqlite3 -cmd '.timeout 20000' $DB "select d.name from apps a join sites s on s.id=a.site join databases d on d.id=a.db where s.domain in ('$d','$k')")
	can $n copies && g apps remove $k --yes >/dev/null 2>&1
	o=$("${run[@]}" remove $d --yes --en 2>&1) || no "$n: remove: $(tail -c 300 <<<"$o")"
	left=$(find $H/$d $H/$k -mindepth 1 ! -path '*/.home*' ! -path '*/.venv*' ! -type d 2>/dev/null | head -3); [ -z "$left" ] || no "$n: files are left: $left"
	for x in $names; do g databases | grep -qw "$x" && no "$n: the database $x is left"; done
	for x in $d $k; do g sites remove $x --yes --files --databases >/dev/null 2>&1; done
	grep -F -f "$SPY.words" "$SPY" | cut -c1-200 | while read -r l; do no "$n: everybody can read the password: $l"; done; : > "$SPY"
	echo "     $n: $(( $(date +%s) - t )) s"
done
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
