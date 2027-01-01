#!/bin/bash
# scan.sh: the virus scan with the real ClamAV and its harmless test file: found, locked up, brought back, called harmless; links and names of a customer do no harm.
. "$(dirname "$0")/lib.sh"; L=/tmp/scan.log
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 400 $L)"; }
ready
A=virus@lab.test; H=virus.lab.test; Q=/home/virus/.quarantine
g accounts | grep -q $A && one "old account" g accounts remove $A --yes
one account g accounts add $A --role customer --name Virus --account virus; one site g sites add $H --php 8.3 --user $A
[ -x /usr/bin/clamscan ] || bad "a scan without the program" g scan run --user $A
one "the program" g software install clamav
for u in clamav-freshclam clamav-daemon; do systemctl is-active -q $u && no "$u stays in memory" || echo "ok   $u does not stay in memory"; done
D=/home/virus/sites/$H/public; S=sites/$H/public
t='X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR'; t="$t-STANDARD-ANTIVIRUS-TEST-FILE!\$H+H*" # what every scanner knows as its test
printf %s "$t" > $D/kotu.php; printf %s "$t" > "$D/iki kelime.php"; echo '<?php echo "acik";' > $D/index.php
printf %s "$t" > /root/gizli.txt; ln -s /root/gizli.txt $D/bag.php; ln -s /root $D/kok; ln -s / /home/virus/hepsi
mkdir "$D/x: Sahte FOUND"; echo ok > "$D/x: Sahte FOUND/a.php"; chown -hR virus: $D /home/virus/hepsi
ok "the first scan" "Done." g scan run --user $A
g scan --user $A --json | tr -d '\n ' > /tmp/scan.json
ok "finds the test file" "$S/kotu.php" cat /tmp/scan.json; ok "and the one with a space" "$S/ikikelime.php" cat /tmp/scan.json; ok "calls it by its name" -i cat <(grep -oi eicar /tmp/scan.json | head -1 | sed 's/.*/-i/')
grep -q 'bag.php\|kok/\|hepsi\|gizli\|Sahte' /tmp/scan.json && no "it followed a link: $(cut -c1-300 /tmp/scan.json)" || echo "ok   it follows no link"
ok "is reachable before" 200 code $H /kotu.php
ok "lock it up" "●" g scan lock "$S/kotu.php" --user $A
ok "the website does not have it" 404 code $H /kotu.php; ok "it belongs to root" "root 700" stat -c '%U %a' $Q
bad "the customer looks into the locked folder" su -s /bin/sh virus -c "ls $Q"
bad "a file nobody found" g scan lock "$S/index.php" --user $A
ok "bring it back" "●" g scan back "$S/kotu.php" --user $A; late "it is back" 200 code $H /kotu.php; ok "and belongs to the customer" virus stat -c %U $D/kotu.php
ok "the second scan" "Done." g scan run --user $A; g scan --user $A --json | tr -d '\n ' > /tmp/scan.json
grep -q '"found":\[[^]]*kotu.php' /tmp/scan.json && no "it mentions the harmless file again" || echo "ok   what came back counts as harmless"
ok "the other one is still found" "$S/ikikelime.php" cat /tmp/scan.json
rm -rf $Q; mkdir /root/hedef; ln -s /root/hedef $Q; chown -h virus: $Q
bad "a link in place of the locked folder" g scan lock "$S/iki kelime.php" --user $A
[ -z "$(ls /root/hedef)" ] && echo "ok   nothing went through the link" || no "a file went through the link"
rm $Q; ok "lock the other one" "●" g scan lock "$S/iki kelime.php" --user $A; ok "delete it" "●" g scan remove "$S/iki kelime.php" --yes --user $A; ok "the folder is empty" 0 sh -c "ls $Q | wc -l"
one nights g scan nights on; ok "every night" '"nights":true' sh -c "gockpit scan --user $A --json | tr -d '\n '"; one nights g scan nights off
one remove g accounts remove $A --yes; ls /var/lib/gockpit*/*/scans/virus.json /etc/gockpit/*/scans/virus.json 2>/dev/null | grep -q . && no "the findings of a deleted account are still there"
rm -r /root/hedef /root/gizli.txt
[ -s $fails ] && { echo "$(grep -c . $fails) problems"; exit 1; } || echo "all good"
