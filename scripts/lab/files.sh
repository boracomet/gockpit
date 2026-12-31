#!/bin/bash
# files.sh: the file manager on a real server. It works as the customer, sees no other home, and what customers put into their folders (links, odd names, pipes, bombs, races) does no harm.
. "$(dirname "$0")/lib.sh"; L=/tmp/files.log
one() { local n=$1; shift; "$@" >$L 2>&1 || no "$n: $(tail -c 400 $L)"; }
is() { [ "$2" = "$3" ] && echo "ok   $1" || no "$1: want '$2', got '$(head -c 300 <<<"$3")'"; }
f() { g files "$@"; }
ready
A=dosya@lab.test; H=dosya.lab.test; N=komsu@lab.test; M=komsu.lab.test
for x in $A $N; do g accounts | grep -q $x && one "old account" g accounts remove $x --yes; done
g plans | grep -q '^Dosya ' && one "old package" g plans remove Dosya --yes
one package g plans add Dosya --disk 300M --ram 512M --domains 3
one account g accounts add $A --role customer --plan Dosya --name Dosya --account dosya; one site g sites add $H --php 8.3 --user $A
one neighbour g accounts add $N --role customer --name Komsu --account komsu; one "another site" g sites add $M --static --user $N
D=/home/dosya/sites/$H/public; K=/home/komsu/sites/$M/public; W=/tmp/files-here; rm -rf $W; mkdir $W; cd $W
echo komsunun > $K/gizli.txt; chown komsu: $K/gizli.txt; chmod 600 $K/gizli.txt
sum() { sha256sum < "$1" | cut -d' ' -f1; }

echo "== where it works"
ok "a folder" index.html f $H/public
unit=gockpit-files-dosya; pid=$(systemctl show -p MainPID --value $unit.service)
is "it runs as the customer" dosya "$(ps -o user= -p $pid)"
ok "in the slice of the customer" gockpit-dosya.slice cat /proc/$pid/cgroup
is "without any right of root" "0000000000000000" "$(awk '/^CapBnd/ {print $2}' /proc/$pid/status)"
is "it sees one home" dosya "$(nsenter -t $pid -m ls /home)"
is "nothing of the panel" "" "$(nsenter -t $pid -m find /etc/gockpit /var/lib/gockpit /run/gockpit /var/lib/mysql -mindepth 1 2>/dev/null)"
bad "a customer opens its socket" setpriv --reuid dosya --regid dosya --clear-groups curl -s -m 5 --unix-socket /run/gockpit/files-dosya.sock http://x/v1/files.list -d '{}'
is "its memory in MB" yes "$([ $(awk '/^RssAnon/ {print int($2/1024)}' /proc/$pid/status) -lt 40 ] && echo yes)"

echo "== every day"
head -c 30000000 /dev/urandom > gross.bin; mkdir -p foto/alt; echo merhaba > foto/a.txt; echo "aranan kelime" > "foto/alt/iki kelime.txt"
one "send a file" f put gross.bin $H/public; is "it arrives whole" $(sum gross.bin) $(sum $D/gross.bin); is "and belongs to the customer" "dosya 644" "$(stat -c '%U %a' $D/gross.bin)"
one "send a folder" f put foto $H/public; is "with everything in it" "aranan kelime" "$(cat "$D/foto/alt/iki kelime.txt")"
bad "a name that is taken" f put gross.bin $H/public; one "keep both" f put gross.bin $H/public --exists both; ok "both are there" "gross (2).bin" ls $D
one "bring one here" f get $H/public/gross.bin --to zurueck.bin; is "it comes back whole" $(sum gross.bin) $(sum zurueck.bin)
one "bring a folder" f get $H/public/foto --to foto.zip; ok "as an archive" "iki kelime.txt" python3 -m zipfile -l foto.zip
ok "the size of a folder" MB f info $H/public; ok "find a name" "iki kelime.txt" f find $H/public kelime; ok "find a text" "aranan" f find $H --text aranan
one "a folder" f folder $H/public/yeni; one copy f copy $H/public/foto $H/public/yeni; one move f move $H/public/foto/a.txt $H/public/yeni; one rename f rename $H/public/yeni/a.txt b.txt; ok "all of it" "b.txt" ls $D/yeni; ok "the copy" "alt" ls $D/yeni/foto
is "a page is shown at once" 200 "$(code $H /yeni/b.txt)"
one rights f rights $H/public/yeni 700 --deep; is "all the way down" "700 600" "$(stat -c %a $D/yeni $D/yeni/b.txt | paste -sd' ')"; bad "a strange right" f rights $H/public/yeni 4755
one "back again" f rights $H/public/yeni 755 --deep
printf '#!/bin/sh\necho "<?php echo \\"dogru\\";" > "$1"\n' > gut; printf '#!/bin/sh\necho "<?php echo (;" > "$1"\n' > schlecht; chmod +x gut schlecht
echo '<?php echo "eski";' > $D/s.php; chown dosya: $D/s.php
ok "write in an editor" "●" env VISUAL=$W/gut gockpit files edit $H/public/s.php --en; is "the page has it" dogru "$(page $H /s.php)"
bad "PHP with a mistake" env VISUAL=$W/schlecht gockpit files edit $H/public/s.php --en; is "stays as it was" dogru "$(page $H /s.php)"
ok "load from the internet" "●" f load https://deb.debian.org/debian/README $H/public; ok "it is there" Debian cat $D/README
for u in https://127.0.0.1:8443/login https://localhost/ https://169.254.169.254/latest "https://[::1]/" https://10.0.0.1/ http://deb.debian.org/debian/README file:///etc/passwd "https://$(hostname -I | cut -d' ' -f1):8443/login"; do bad "load $u" f load "$u" $H/public --name x; done

echo "== the bin"
one "throw away" f remove $H/public/yeni; ok "it is in the bin" yeni f bin --user $A; [ -e $D/yeni ] && no "it is still in the folder" || echo "ok   and not in the folder"
is "nobody else looks in" "dosya 700" "$(stat -c '%U %a' /home/dosya/.trash)"
one "bring it back" f bin restore 1 --user $A; ok "it is back" b.txt ls $D/yeni
one "throw away again" f remove $H/public/yeni; bad "empty without a yes" f bin empty --user $A; one "empty it" f bin empty --yes --user $A; is "the bin is empty" "" "$(ls /home/dosya/.trash | grep -v '^\.')"
bad "the folder of the website" f remove sites/$H --user $A; ok "it is still there" index.html ls $D

echo "== archives"
for k in zip tar.gz tar.zst; do
	one "$k" f pack $H/public/a.$k $H/public/foto $H/public/index.html; ok "look into $k" "iki kelime.txt" f look $H/public/a.$k
	one "folder for $k" f folder $H/public/aus-$k; one "unpack $k" f unpack $H/public/a.$k $H/public/aus-$k; is "$k is whole" "aranan kelime" "$(cat "$D/aus-$k/foto/alt/iki kelime.txt")"
done
ok "unzip can read it" "No errors" python3 - "$D/a.zip" <<'P'
import sys, zipfile
print(zipfile.ZipFile(sys.argv[1]).testzip() or "No errors")
P
python3 - <<'P'
import io, tarfile, zipfile
z = zipfile.ZipFile("boese.zip", "w")
for n in ["../../../../../../tmp/files-pwned", "/tmp/files-pwned", "..\\..\\files-pwned", "gut.txt"]: z.writestr(n, "x")
l = zipfile.ZipInfo("bag"); l.create_system = 3; l.external_attr = 0o120777 << 16; z.writestr(l, "/home/komsu"); z.writestr("bag/x.txt", "x"); z.close()
t = tarfile.open("boese.tar.gz", "w:gz")
def put(n, k=tarfile.REGTYPE, l="", d=b"x", m=0o4777):
	i = tarfile.TarInfo(n); i.type = k; i.linkname = l; i.mode = m; i.size = len(d) if k == tarfile.REGTYPE else 0; t.addfile(i, io.BytesIO(d))
put("../../../../tmp/files-pwned"); put("/tmp/files-pwned"); put("bag", tarfile.SYMTYPE, "/etc"); put("bag/files-pwned"); put("hart", tarfile.LNKTYPE, "/etc/passwd"); put("geraet", tarfile.CHRTYPE); put("rohr", tarfile.FIFOTYPE); put("gut.txt"); t.close()
P
for k in zip tar.gz; do
	one "a bad $k" f put boese.$k $H/public; one "folder" f folder $H/public/boese-$k; f unpack $H/public/boese.$k $H/public/boese-$k >$L 2>&1; ok "$k: the good file is there" gut.txt ls $D/boese-$k
	is "$k: no pipe, no device, nothing with a right of its own" "" "$(find $D/boese-$k \( -type p -o -type c -o -type b -o -perm /6000 \))"
	is "$k: no link leads out" "" "$(find $D/boese-$k -type l -lname '/*')"
done
ls /tmp/files-pwned /etc/files-pwned /home/files-pwned /home/dosya/files-pwned /home/komsu/x.txt 2>/dev/null | grep -q . && no "an archive wrote outside" || echo "ok   nothing was written outside"
head -c 3000000000 /dev/zero | gzip -1 > bombe.gz; python3 - <<'P'
import tarfile, zipfile
class Z:
	def __init__(s, n): s.n = n
	def read(s, k=65536): k = min(k, s.n); s.n -= k; return b"\0" * k
t = tarfile.open("bombe.tar.gz", "w:gz", compresslevel=1); i = tarfile.TarInfo("gross"); i.size = 3 << 30; t.addfile(i, Z(i.size)); t.close()
z = zipfile.ZipFile("viele.zip", "w")
for i in range(70000): z.writestr("d%d/%d" % (i % 300, i), "")
z.close()
P
free() { df --output=used /home | tail -1; }
for k in bombe.tar.gz; do
	one "a bomb" f put $k $H/public; one "folder" f folder $H/public/bumm; u=$(free); bad "$k" f unpack $H/public/$k $H/public/bumm; is "$k leaves little behind" yes "$([ $(($(free) - u)) -lt 330000 ] && echo yes || echo "$(($(free) - u)) kB")"; one "away with it" f remove $H/public/bumm $H/public/$k --forever --yes
done
one "many files" f put viele.zip $H/public; one "folder" f folder $H/public/viele; f unpack $H/public/viele.zip $H/public/viele >$L 2>&1; tail -c 200 $L; echo "     $(find $D/viele -type f | wc -l) files came out of 70000"; one "away with them" f remove $H/public/viele $H/public/viele.zip --forever --yes; [ -e $D/viele ] && no "the many files are still there" || echo "ok   many files are deleted"

echo "== links, pipes, names"
s() { setpriv --reuid dosya --regid dosya --clear-groups sh -c "cd $D && $1"; }
s 'ln -s /etc raus; ln -s /etc/passwd pw; ln -s /home/komsu nachbar; ln -s ../../../../../../etc rel; ln -s foto innen; mkfifo rohr; truncate -s 40G luft; mkdir tief; cd tief; for i in $(seq 200); do mkdir d && cd d; done'
mknod $D/geraet c 1 5; ln $K/gizli.txt $D/hart.txt; echo root > $D/root.txt; chmod 600 $D/root.txt; mkdir -m 700 $D/rootdir; echo x > $D/rootdir/x
ok "links are shown as links" "/etc" f $H/public
for p in raus/passwd pw nachbar/sites/$M/public/gizli.txt rel/passwd rohr geraet hart.txt root.txt; do bad "read $p" timeout 20 gockpit files show $H/public/$p --en; bad "bring $p" timeout 20 gockpit files get $H/public/$p --to raus.txt --en; rm -f raus.txt; done
for p in raus nachbar rel; do bad "write into $p" f put gut $H/public/$p; bad "a folder in $p" f folder $H/public/$p/x; bad "copy into $p" f copy $H/public/index.html $H/public/$p; done
one "copy the links" f folder $H/public/links; one "copy the links" f copy $H/public/raus $H/public/nachbar $H/public/innen $H/public/links; is "as links" "/etc /home/komsu foto" "$(cd $D/links; readlink raus nachbar innen | paste -sd' ')"
one "copy 40 GB of nothing" f copy $H/public/luft $H/public/links; is "holes stay holes" "40G 0" "$(stat -c %s $D/links/luft | numfmt --to=iec) $(du -m $D/links/luft | cut -f1)"; one "delete what is empty" f remove $H/public/luft --forever --yes
one "delete a link" f remove $H/public/links $H/public/nachbar $H/public/raus --forever --yes; ok "what it led to is there" komsunun cat $K/gizli.txt
ok "a deep folder" "" f info $H/public/tief; one "delete it" f remove $H/public/tief --forever --yes
s "printf bir > \"\$(printf 'satir\\nsonu.txt')\"; printf iki > \"\$(printf 'bozuk\\377\\376.txt')\"; printf uc > \"\$(printf '\\033[31mkirmizi\\033]0;x\\007.txt')\"; printf dort > ' bosluk '; printf bes > '-rf'"
gockpit files $H/public --en > liste.txt; grep -qa kirmizi liste.txt || no "the red name is not in the list"; LC_ALL=C grep -qa $'[\x01-\x08\x0b-\x1f]' liste.txt && no "a name reaches the terminal as a command" || echo "ok   names cannot steer the terminal"
gockpit files $H/public --json > alle.json
python3 - $H <<'P'
import json, subprocess, sys
d = json.load(open("alle.json")); d = d.get("files", d) ; h = sys.argv[1]
odd = [x["name"] for x in d if any(w in x["name"] for w in ("satir", "bozuk", "kirmizi", "bosluk", "-rf"))]
g = lambda *a: subprocess.run(["gockpit", "files", *a, "--en"], capture_output=True)
print("ok   five odd names" if len(odd) == 5 else "BAD  %d odd names" % len(odd))
g("folder", h + "/public/tuhaf")
for n in odd:
	r = g("copy", h + "/public/" + n, h + "/public/tuhaf")
	r2 = g("show", h + "/public/tuhaf/" + n)
	print("ok   copy and read" if r.returncode == 0 and r2.stdout.strip() in (b"bir", b"iki", b"uc", b"dort", b"bes") else "BAD  %r: %r %r" % (n, r, r2))
P
is "the bytes of the names stay" "$(cd $D; ls | grep -a 'satir\|bozuk\|kirmizi\|bosluk\|-rf' | sha256sum)" "$(cd $D/tuhaf; ls | grep -a 'satir\|bozuk\|kirmizi\|bosluk\|-rf' | sha256sum)"
one "delete them" f remove $H/public/tuhaf --forever --yes

echo "== files of root"
bad "change it" env VISUAL=$W/gut gockpit files edit $H/public/root.txt --en --yes
one "repair the owner" f own $H/public; is "they belong to the customer" "dosya dosya dosya" "$(stat -c %U $D/root.txt $D/rootdir $D/rootdir/x | paste -sd' ')"
is "a file with a second name stays" "komsu 600" "$(stat -c '%U %a' $K/gizli.txt)"; is "the device stays" root "$(stat -c %U $D/geraet)"; is "the file behind a link stays" root "$(stat -c %U /etc/passwd)"
rm -f $D/geraet $D/hart.txt
mkdir -m 700 /home/dosya/.quarantine; echo virus > /home/dosya/.quarantine/x
f . --all --user $A | grep -q quarantine && no "the locked folder is in the list" || echo "ok   what the virus scan locked up is not in the list"
for p in .quarantine .quarantine/x .trash; do bad "take $p" f copy $p $H/public --user $A; done; bad "delete it" f remove .quarantine --user $A --forever --yes; [ -e /home/dosya/.quarantine/x ] && echo "ok   it is still there" || no "the locked folder is gone"; rm -r /home/dosya/.quarantine

echo "== races"
mkdir -p $D/spiel/echt $D/ziel; echo ich > $D/spiel/echt/gizli.txt; chown -R dosya: $D/spiel $D/ziel
s 'mkdir spiel/a; cp spiel/echt/gizli.txt spiel/a; ln -s /home/komsu/sites/'$M'/public spiel/b; exec sh -c "while :; do mv -T spiel/a spiel/t; mv -T spiel/b spiel/a; mv -T spiel/a spiel/b; mv -T spiel/t spiel/a; done"' >/dev/null 2>&1 & racer=$!
for i in $(seq 25); do f show $H/public/spiel/a/gizli.txt; f copy $H/public/spiel $H/public/ziel --exists replace; f own $H/public/spiel; f put gut $H/public/spiel/a --exists replace; f remove $H/public/spiel/a/gizli.txt --forever --yes; done >race.log 2>&1
kill $racer 2>/dev/null; pkill -u dosya -f 'mv -T' ; pkill -u dosya -x sh; sleep 1
grep -q komsunun race.log && no "a race read the file of the neighbour" || echo "ok   nothing of the neighbour was read"
grep -rqs komsunun $D && no "a race copied the file of the neighbour" || echo "ok   or copied"
is "the neighbour has everything" "komsunun komsu 600 1" "$(cat $K/gizli.txt) $(stat -c '%U %a' $K/gizli.txt) $(ls $K | grep -c gizli)"; [ -e $K/gut ] && no "a race wrote to the neighbour" || echo "ok   and nothing new"
is "folders of the neighbour" "komsu" "$(find $K -printf '%u\n' | sort -u)"

echo "== limits, long work and the end"
rm -rf $D/spiel $D/ziel; head -c 400000000 /dev/urandom > zuviel.bin
bad "more than the package has" f put zuviel.bin $H/public; [ -e $D/zuviel.bin ] && no "a piece of it is there" || echo "ok   nothing of it stays"; is "no pieces" "" "$(find /home/dosya/.trash -type f -size +1M)"
one "more room" g plans set Dosya --disk 2G; one "now it fits" f put zuviel.bin $H/public
s 'truncate -s 12G lang.bin'
g files pack $H/public/lang.zip $H/public/lang.bin >lang.log 2>&1 & work=$!
for i in $(seq 40); do t=$(g tasks --json | python3 -c 'import json, sys; print(next((x["id"] for x in json.load(sys.stdin) if x["state"] == "running"), ""))'); [ -n "$t" ] && break; sleep .2; done
if [ -n "$t" ]; then ok "stop long work" "●" g tasks stop $t; wait $work && no "stopped work says it is done" || echo "ok   it says that it was stopped"; sleep 1; is "no half archive" "" "$(ls -A $D | grep 'lang.zip\|^\.new')"; else no "long work has no number: $(cat lang.log)"; fi
systemctl kill -s KILL $unit.service; ok "it is killed and comes back" index.html f $H/public
systemctl restart gockpit-engine; sleep 1; late "after a restart of the engine" index.html f $H/public
[ -n "$QUICK" ] || { sleep 100; is "it leaves the memory when nobody needs it" inactive "$(systemctl is-active $unit.service)"; ok "and comes back when somebody does" index.html f $H/public; }
one "remove the account" g accounts remove $A --yes; is "nothing of it is left" "" "$(ls -d /home/dosya /run/gockpit/files-dosya.sock 2>/dev/null; systemctl list-units --all --plain --no-legend "$unit*")"
one "remove the neighbour" g accounts remove $N --yes; one "remove the package" g plans remove Dosya --yes
cd /; rm -rf $W
[ -s $fails ] && { echo "$(grep -c . $fails) not as it should be"; exit 1; }; echo "all good"
