# own.sh: a part of check.sh. Customers and resellers send their backups to places of their own. Such a place has to lie on
# the open internet, so a second small computer stands beside this one, with a public number and a certificate it trusts.
part "places of customers"
. "$(dirname "$0")/places.sh"
OUT=198.51.100.7
ip netns del depo 2>/dev/null; ip link del depo0 2>/dev/null
ip netns add depo && ip link add depo0 type veth peer name depo1 netns depo && ip addr add 198.51.100.1/24 dev depo0 && ip link set depo0 up &&
	ip -n depo addr add $OUT/24 dev depo1 && ip -n depo link set depo1 up && ip -n depo link set lo up || no "the second computer does not start"
D=/root/depo; mkdir -p $D /srv/places/ali /srv/places/alidav /srv/places/ali/kova
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=Lab" -keyout $D/ca.key -out $D/ca.crt 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj "/CN=depo.lab.test" -keyout $D/key -out $D/csr 2>/dev/null
printf 'subjectAltName=DNS:depo.lab.test,DNS:iceri.lab.test,DNS:iki.lab.test,IP:%s' $OUT > $D/ext; openssl x509 -req -in $D/csr -CA $D/ca.crt -CAkey $D/ca.key -days 30 -extfile $D/ext -out $D/crt 2>/dev/null
cp $D/ca.crt /usr/local/share/ca-certificates/lab-depo.crt; update-ca-certificates > /dev/null 2>&1
grep -q iki.lab.test /etc/hosts || printf '%s depo.lab.test iki.lab.test\n127.0.0.1 iceri.lab.test iki.lab.test\n' $OUT >> /etc/hosts
cat > $D/away.py <<'PY'
# answers everything with "go to the server you came from"
import http.server, ssl, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        s.send_response(307); s.send_header("Location", "https://iceri.lab.test:9443" + s.path); s.send_header("Content-Length", "0"); s.end_headers()
    do_HEAD = do_PUT = do_POST = do_GET
h = http.server.ThreadingHTTPServer(("0.0.0.0", 9005), H)
c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain(sys.argv[1] + "/crt", sys.argv[1] + "/key")
h.socket = c.wrap_socket(h.socket, server_side=True); h.serve_forever()
PY
systemctl stop out-s3 out-dav out-ssh out-away in-s3 2>/dev/null; systemctl reset-failed 2>/dev/null
R="systemd-run -q -p NetworkNamespacePath=/run/netns/depo"; TLS="--cert $D/crt --key $D/key"
$R --unit=out-s3 /opt/rclone serve s3 --addr :9000 $TLS --auth-key "$PLACE_USER,$PLACE_WORD" /srv/places/ali
$R --unit=out-dav /opt/rclone serve webdav --addr :9001 $TLS --user "$PLACE_USER" --pass "$PLACE_WORD" /srv/places/alidav
$R --unit=out-ssh /usr/sbin/sshd -D -o PidFile=none -p 2222
$R --unit=out-away python3 -I $D/away.py $D
# The same storage on this server itself: it would work if anybody could get there.
systemd-run -q --unit=in-s3 /opt/rclone serve s3 --addr :9443 $TLS --auth-key "$PLACE_USER,$PLACE_WORD" /srv/places/ali; sleep 2
KEYS="--user $PLACE_USER --password $PLACE_WORD"
own() { a backups places add "$@"; }
ok own-s3 "there and back" own s3 --name Benim --endpoint https://depo.lab.test:9000 --bucket kova --path yedek $KEYS --when never --keep 2
ok own-dav "there and back" own webdav --name Bulut --endpoint https://$OUT:9001 --path yedek $KEYS
ok own-sftp "SHA256:" own sftp --name Kutu --host $OUT:2222 --path kendi --user depo --password $PLACE_WORD
bad fourth-place own s3 --name Dort --endpoint https://depo.lab.test:9000 --bucket kova $KEYS
ok three-less "" a backups places remove Bulut --yes
for where in https://127.0.0.1:9443 https://iceri.lab.test:9443 https://198.51.100.1:9443 "https://$(hostname -I | awk '{ print $1 }'):9443" "https://[::ffff:127.0.0.1]:9443" https://169.254.169.254; do
	ok "inside $where" "inside the server" own s3 --name Iceri --endpoint "$where" --bucket kova $KEYS
done
# This name has an address outside, where nobody answers, and one inside. The first look lets it pass, the door does not.
ok inside-second-address "inside the server" own s3 --name Iceri --endpoint https://iki.lab.test:9443 --bucket kova $KEYS
ok inside-sftp "inside the server" own sftp --name Iceri --host 127.0.0.1 --user depo --password $PLACE_WORD
ok inside-redirect "leads on to another" own s3 --name Iceri --endpoint https://$OUT:9005 --bucket kova $KEYS
ok inside-redirect-dav "leads on to another" own webdav --name Iceri --endpoint https://$OUT:9005 $KEYS
journalctl -u in-s3 --no-pager -o cat | grep -q "HTTP/" && no "something reached the storage inside"
bad own-disk own local --name Iceri --path /srv/places; bad own-plain own s3 --name Iceri --endpoint http://$OUT:9000 --bucket kova $KEYS
ok admin-certificate "certificate" g backups places add s3 --name Yonetici --endpoint https://127.0.0.1:9443 --bucket kova $KEYS
ok admin-inside "there and back" g backups places add s3 --name Yonetici --endpoint https://iceri.lab.test:9443 --bucket kova --path yonetici $KEYS --share bayi@lab.test
ok own-everywhere Done. a backup ali@lab.test; ok own-listed Benim a backups; ok own-shared Yonetici a backups
[ -d /srv/places/ali/kova/yedek/ali ] && [ -d /home/depo/kendi/ali ] || no "the folder is not named by the account"
grep -rqa "merhaba\|Kahve\|evim.test" /srv/places /home/depo/kendi && no "an own place can read what is in the backups"
for w in Benim Kutu Yonetici; do
	rm -f $H/evim.test/public/db.php; ok "own-from-$w" Done. a restore ali@lab.test "$(short ali $w)" --yes --path sites/evim.test/public; ok "own-from-$w-back" db=elma page evim.test /db.php
done
S=$(short ali Benim); rm -f /tmp/own.tar.gz; ok own-get ● a backups get ali@lab.test "$S" /tmp/own.tar.gz --path home/sites/evim.test/public; ok own-get-holds db.php tar -tzf /tmp/own.tar.gz
bad own-neighbour g backups files ali "$S" --as info@lab.test; bad own-neighbour-place g backups places test Benim --as info@lab.test; bad own-neighbour-remove g backups remove ali "$S" --yes --as info@lab.test
ok own-remove "" a backups remove ali@lab.test "$S" --yes
P=$(a api GET /backups/places; a api GET /backups; g api GET "/backups?user=$(gockpit api GET /customers | grep -o '"id":[0-9]*,"role":"customer","parent":[0-9]*,"email":"ali@lab.test"' | grep -o '[0-9]*' | head -1)")
grep -q "$PLACE_WORD" <<<"$P" && no "a key came back"; grep -q "9443" <<<"$(a api GET /backups/places; a api GET /backups)" && no "a customer reads where a shared place is"
journalctl -u gockpit -u gockpit-engine --no-pager | grep -q "$PLACE_WORD" && no "a key is in the log"
systemctl stop out-s3; a backup ali@lab.test > /tmp/half 2>&1 && no "an own place that is away was not noticed"; grep -q "Yonetici" /tmp/half || no "the other places were left out"
ok own-failed "▲ Benim" a backups
ok own-out "" a backups places remove Benim --yes; ok own-out-2 "" a backups places remove Kutu --yes; ok own-out-3 "" g backups places remove Yonetici --yes
systemctl stop out-dav out-ssh out-away in-s3 lab-s3 lab-dav 2>/dev/null; ip netns del depo; rm -f /usr/local/share/ca-certificates/lab-depo.crt; update-ca-certificates --fresh > /dev/null 2>&1
