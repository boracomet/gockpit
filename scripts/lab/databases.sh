# databases.sh: the parts of check.sh about databases. check.sh reads it, the website and the customer it uses are there by then.

part "the panel's own data"
own() { stat -c '%U %a' /var/lib/gockpit/database; }
ok own-file SQLite g database
ok own-to-postgres "PostgreSQL" g database move postgres; ok own-place "PostgreSQL" g database; ok own-secret "gockpit 600" own
ok own-people ali@lab.test g accounts; ok own-writes "" g cron add st.lab.test "0 3 * * *" "echo moved"
ok own-doctor "database of the panel is whole" g api GET /doctor
[ -e /var/lib/gockpit/panel.db ] && no "the old file is still in use"; ls /var/lib/gockpit/panel-2*.db >/dev/null 2>&1 || no "there is no copy of the old data"
bad own-stranger setpriv --reuid ali --regid ali --clear-groups psql -h /var/run/postgresql gockpit -c "select 1"; ok own-root 1 setpriv --reuid gockpit --regid gockpit --clear-groups psql -h /var/run/postgresql gockpit -c "select 1"
bad own-wrong g database move postgres://x:y@127.0.0.1:1/x; ok own-still "PostgreSQL" g database
ok own-back SQLite g database move sqlite; ok own-kept "echo moved" g cron

part "mysql and mongodb"
g sites set php.lab.test --php 8.4 >/dev/null # MySQL 8.4 does not talk to a PHP before 7.4
g accounts | grep -q veli@lab.test || g accounts add veli@lab.test --role customer --account veli >/dev/null
ok mysql Done. g software install mysql; ok mongodb Done. g software install mongodb; ok own-versions 8.4 g software
q() { g databases query "$@"; }
# secret NAME [OPTION...]: makes a database and prints only its password
secret() { g databases add "$@" | sed -n 's/^ *Password:* *//p' | tr -d ' '; }
M=$(secret magaza --engine mysql --site php.lab.test); [ -n "$M" ] || no "no password for the MySQL database"
D=$(secret sepet --engine mongodb --site php.lab.test); [ -n "$D" ] || no "no password for the MongoDB database"
VM=$(secret kasa --engine mysql --user veli@lab.test); VD=$(secret defter --engine mongodb --user veli@lab.test)
bad my-twice g databases add magaza --engine mysql --site php.lab.test; bad mongo-twice g databases add sepet --engine mongodb --site php.lab.test
ok my-version 8.4 q ali_magaza "select version()"; ok my-write "" q ali_magaza "create table t(a int primary key, b varchar(20)); insert into t values (1,'kiraz'); create view v as select b from t"; ok my-view kiraz q ali_magaza "select * from v"
ok mongo-write 1 q ali_sepet "db.t.insertOne({a: 1, b: 'kiraz', c: {d: [1, 2]}})"; ok mongo-read kiraz q ali_sepet "db.t.find({a: {\$gt: 0}}).limit(5)"; ok mongo-list t q ali_sepet "show collections"
bad mongo-other q ali_sepet '{"listDatabases": 1}'; bad mongo-user q ali_sepet '{"createUser": "x", "pwd": "y", "roles": ["root"]}'; bad mongo-js q ali_sepet 'db.t.find({$where: "true"})'
bad my-other q ali_magaza "select * from mysql.user"; bad my-file q ali_magaza "select load_file('/etc/passwd') into outfile '/tmp/x'"
# As a program of the first customer: asks KIND USER PASSWORD DATABASE for what is in t
cat > $H/php.lab.test/ask.php <<'P'
<?php [, $kind, $user, $pass, $db] = $argv;
if ($kind == 'mongodb') {
	$m = new MongoDB\Driver\Manager('mongodb://127.0.0.1:27017', $user == '-' ? [] : ['username' => $user, 'password' => $pass, 'authSource' => $user]);
	foreach ($m->executeQuery("$db.t", new MongoDB\Driver\Query([])) as $d) echo 'found ', $d->b;
} else echo 'found ', (new PDO($kind == 'mysql' ? "mysql:host=127.0.0.1;port=3307;dbname=$db" : "$kind:host=127.0.0.1;dbname=$db", $user, $pass))->query('select b from t')->fetchColumn();
P
chown ali: $H/php.lab.test/ask.php
ask() { g run php.lab.test php ask.php "$@"; }
q veli_kasa "create table t(b varchar(20)); insert into t values ('nar')" >/dev/null; q veli_defter "db.t.insertOne({b: 'nar'})" >/dev/null
ok my-php "found kiraz" ask mysql ali_magaza "$M" ali_magaza; ok my-owner "found nar" ask mysql veli_kasa "$VM" veli_kasa; bad my-stranger ask mysql ali_magaza "$M" veli_kasa
ok mongo-php "found kiraz" ask mongodb ali_sepet "$D" ali_sepet; ok mongo-owner "found nar" ask mongodb veli_defter "$VD" veli_defter; bad mongo-stranger ask mongodb ali_sepet "$D" veli_defter; bad mongo-nobody ask mongodb - - ali_sepet
ok my-new-password Password g databases password ali_magaza; bad my-old-password ask mysql ali_magaza "$M" ali_magaza
ok mongo-new-password Password g databases password ali_sepet; bad mongo-old-password ask mongodb ali_sepet "$D" ali_sepet
# Out, away, and in again; the dump of one customer goes into the database of another one under its new name
rm -f /root/m.gz /root/d.gz; ok my-export m.gz g databases export ali_magaza /root/m.gz; ok mongo-export d.gz g databases export ali_sepet /root/d.gz
q ali_magaza "drop view v; drop table t" >/dev/null; q ali_sepet "db.t.drop()" >/dev/null
ok my-import "" g databases import ali_magaza /root/m.gz; ok my-again kiraz q ali_magaza "select * from v"
ok mongo-import "" g databases import ali_sepet /root/d.gz; ok mongo-again kiraz q ali_sepet "db.t.findOne()"
ok mongo-moved "" g databases import veli_defter /root/d.gz; ok mongo-there kiraz q veli_defter "db.t.findOne()"; bad mongo-replaced grep nar <(q veli_defter "db.t.find()")
echo "use mysql; select * from user;" > /root/evil.sql; bad my-evil g databases import ali_magaza /root/evil.sql
printf '\\! touch /tmp/started\nselect 1;\n' > /root/evil.sql; rm -f /tmp/started # a file may hold a command for the program that reads it
for d in ali_magaza ali_dene; do bad "shell-$d" g databases import $d /root/evil.sql; done; bad shell-started test -e /tmp/started
ok own-backup Done. g backup ali; for d in ali_magaza ali_sepet; do g backups files ali latest | grep -q "database *$d" || no "$d is not in the backup"; done
q ali_magaza "update t set b='bozuk'" >/dev/null; q ali_sepet "db.t.updateMany({}, {\$set: {b: 'bozuk'}})" >/dev/null
for d in ali_magaza ali_sepet; do ok "own-restore-$d" Done. g restore ali latest --yes --database $d; done; ok my-restored kiraz q ali_magaza "select * from v"; ok mongo-restored kiraz q ali_sepet "db.t.findOne()"
. "$(dirname "$0")/datausers.sh"
bad own-remove g software remove mysql --yes; bad own-remove2 g software remove mongodb --yes
ok my-remove "" g databases remove veli_kasa --yes; ok mongo-remove "" g databases remove veli_defter --yes
# An older version, as far as the panel knows: the newer one takes its place and finds the data
O=/opt/gockpit/mongodb; N=$(readlink $O/current); mv $O/$N $O/9.0.1; ln -sfn 9.0.1 $O/current; systemctl restart gockpit-mongodb
ok own-news 9.0.1 g updates look; ok own-newer Done. g updates install --safety; ok own-newest "$N" readlink $O/current; ok own-old-data kiraz q ali_sepet "db.t.findOne()"; [ -e $O/9.0.1 ] && no "the old version is still there"
ss -ltnH | grep -E ':(3307|27017|33060) ' | grep -vq 127.0.0.1 && no "a database listens to the whole world"

part "tools for databases"
ok adminer Done. g software install adminer; ok phpmyadmin Done. g software install phpmyadmin; ok tool-choice Saved g databases tool mysql phpmyadmin
W=https://127.0.0.1:8445; J=/root/jar
# visit DATABASE [JAR]: opens it and prints the address of the visit; the page is in /root/page
visit() { local u; u=$(g databases open "$1" | grep -o 'https://[^ ]*' | sed "s#https://[^/]*#$W#"); echo "$u" > /root/ticket; rm -f $J; curl -skL -m 60 -c $J -b $J -o /root/page -w '%{url_effective}' "$u" | grep -o "$W/v/[a-z0-9A-Z]*/"; }
see() { cat /root/page; }
status() { curl -sk -m 25 -o /dev/null -w '%{http_code}' "$@"; }
V=$(visit ali_magaza); ok pma-opens "phpMyAdmin" see; ok pma-css 200 status -b $J "${V}themes/pmahomme/css/theme.css"; ok pma-script "Messages" curl -sk -b $J "${V}js/messages.php?l=en&v=5"; ok pma-closed 404 status -b $J "${V}config.inc.php"
ok pma-data ali_magaza curl -sk -b $J -c $J "${V}index.php?route=/server/databases"; curl -sk -b $J "${V}index.php?route=/server/databases" | grep -q veli_ && no "phpMyAdmin shows databases of others"
ok ticket-once 410 status "$(cat /root/ticket)"; ok visit-needs-cookie 410 status "$V"; ok visit-other-site 410 status -b $J -H "Sec-Fetch-Site: cross-site" -d x=1 "${V}index.php"
ok visit-user ali ps -o user= -C php-fpm8.3 -C php-fpm8.4; systemctl show 'gockpit-visit-*' -p Slice --value | grep -qv 'gockpit-ali.slice\|^$' && no "a tool runs outside the slice of its customer"
bad visit-socket setpriv --reuid veli --regid veli --clear-groups ls "$(ls -d /run/gockpit/visits/*/ | head -1)"; g api GET /databases | grep -q "$(basename "$V")" && no "the visit stands in the list"
ok visit-ends 410 status -b $J "${V}.end"; ok visit-over 410 status -b $J "$V"; systemctl list-units 'gockpit-visit-*' --no-legend | grep -q . && no "a tool runs on after its visit"
# What is made on a visit keeps working after it
g databases tool mysql adminer >/dev/null; V=$(visit ali_magaza); A="${V}?username=ali_magaza&db=ali_magaza&sql="; K=$(curl -sk -b $J -c $J "$A" | grep -o "name='token' value='[^']*'" | head -1 | cut -d"'" -f4)
ok adminer-sql "kiraz" curl -sk -b $J -c $J "$A" --data-urlencode "query=create view gez as select b from t; select * from gez" --data-urlencode "token=$K"
ok adminer-fixed 303 status -b $J "${V}?server=127.0.0.1&username=root&db=mysql"; ok adminer-sqlite 303 status -b $J "${V}?sqlite=&username=ali_magaza&db=/etc/passwd"; status -b $J "${V}.end" >/dev/null
ok visit-made-view kiraz q ali_magaza "select * from gez"
V=$(visit ali_sepet); ok adminer-mongo "ali_sepet" see; ok adminer-mongo-row kiraz curl -sk -b $J -c $J "${V}?mongo=&username=ali_sepet&db=ali_sepet&select=t"
g databases add pgez --engine postgresql --site php.lab.test >/dev/null; q ali_pgez "create table t(b text); insert into t values ('kiraz')" >/dev/null; V=$(visit ali_pgez); ok adminer-pg-row kiraz curl -sk -b $J -c $J "${V}?pgsql=&username=ali_pgez&db=ali_pgez&ns=public&select=t"
# From a browser: only for the person who opened it, only while that person is signed in
P=https://127.0.0.1:8443; enter() { local p; p=$(g password "$1@lab.test" | grep -o '[^ ]*$' | tail -1); rm -f /root/$1.jar; curl -sk -c /root/$1.jar -H 'Accept: application/json' --data-urlencode "email=$1@lab.test" --data-urlencode "password=$p" $P/login; }
ok sign-in '"ok":true' enter ali; ok sign-in-2 '"ok":true' enter veli; N=$(g api GET /databases | tr '{' '\n' | grep '"ali_magaza"' | grep -o '"id":[0-9]*' | head -1 | cut -d: -f2)
from() { curl -sk -b /root/$1.jar -c /root/$1.jar -X POST -H 'Accept: application/json' "$P/databases/$N/open"; }
bad visit-stranger grep url <(from veli); TK=$(from ali | grep -o '"url":"[^"]*' | cut -d'"' -f4); [ -n "$TK" ] || no "ali cannot open the own database"
ok ticket-other-person 410 status -b /root/veli.jar "$TK"; TK=$(from ali | grep -o '"url":"[^"]*' | cut -d'"' -f4)
V=$(curl -skL -b /root/ali.jar -c /root/ali.jar -o /root/page -w '%{url_effective}' "$TK" | grep -o "$W/v/[a-z0-9A-Z]*/"); ok visit-own Adminer see; cp /root/ali.jar /root/old.jar
curl -sk -b /root/ali.jar -c /root/ali.jar -X POST $P/logout -o /dev/null; ok visit-after-logout 410 status -b /root/old.jar "$V"
ok drop-ends "" g databases remove ali_pgez --yes; ok tool-remove "" g software remove adminer --yes; bad tool-gone g databases open ali_sepet; ok tool-again Done. g software install adminer

part "fast memory of a customer's own"
g sites | grep -q wp.lab.test || g sites add wp.lab.test --app wordpress --user ali@lab.test >/dev/null
ok fast-redis Done. g software install redis; ok fast-memcached Done. g software install memcached; ok fast-on Done. g cache on redis --memory 48 --user ali@lab.test; ok fast-on2 Done. g cache on memcached --memory 32 --user ali@lab.test
R=/run/gockpit-redis/ali/redis.sock; M=/run/gockpit-memcached/ali/memcached.sock; as() { local u=$1; shift; setpriv --reuid "$u" --regid "$u" --clear-groups "$@"; }
ok fast-where "unix://$R" g cache --user ali@lab.test; ok fast-own PONG as ali redis-cli -s $R ping; bad fast-stranger as veli redis-cli -s $R ping; bad fast-stranger2 as veli ls /run/gockpit-memcached/ali
ok fast-user ali stat -c %U $R; ok fast-slice gockpit-ali.slice systemctl show -p Slice gockpit-redis-ali gockpit-memcached-ali; ok fast-cap 50331648 as ali redis-cli -s $R config get maxmemory; ok fast-forgets allkeys-lru as ali redis-cli -s $R config get maxmemory-policy
ss -lntpH | grep -E 'redis|memcached' | grep -vE '127.0.0.1:(6379|11211)|\[::1\]:(6379|11211)' | grep -q . && no "a private one listens on a port"
as ali redis-cli -s $R set meyve kiraz >/dev/null; as ali redis-cli -s $R bgsave >/dev/null; sleep 1; find / -xdev -name '*.rdb' -newer /root/ticket -not -path '/proc/*' -not -path '/var/lib/redis/*' 2>/dev/null | grep -q . && no "a private Redis writes to the disk"
D=/home/ali/sites/php.lab.test; P=$(find $D -maxdepth 2 -name 'index.*' | head -1 | xargs dirname)
echo '<?php $r = new Redis; $r->connect(substr(getenv("REDIS_URL"), 7)); $m = new Memcached; $m->addServer(getenv("MEMCACHED_SOCKET"), 0); $m->set("a", "nar"); echo $r->get("meyve"), " ", $m->get("a"), " "; try { $o = new Redis; $o->connect("127.0.0.1", 6379, 2); echo "OPEN"; } catch (Exception $e) { echo "closed"; }' > "$P/fast.php"; chown ali:ali "$P/fast.php"
ok fast-page "kiraz nar closed" curl -sk --resolve php.lab.test:443:127.0.0.1 https://php.lab.test/fast.php; rm -f "$P/fast.php"
ok fast-wp $R g run wp.lab.test "wp --path=public config get WP_REDIS_PATH"; ok fast-plugin "" g run wp.lab.test "wp --path=public plugin install redis-cache --activate"; ok fast-enable "" g run wp.lab.test "wp --path=public redis enable"; ok fast-status Connected g run wp.lab.test "wp --path=public redis status"
ok fast-wp-page "WordPress" curl -skL --resolve wp.lab.test:443:127.0.0.1 https://wp.lab.test/; ok fast-wp-keys "wp.lab.test:" as ali redis-cli -s $R --scan --pattern 'wp.lab.test:*'
ok fast-pause "" g accounts pause ali@lab.test; [ -e $R ] && no "the Redis of a paused account runs"; ok fast-resume "" g accounts resume ali@lab.test; ok fast-again PONG as ali redis-cli -s $R ping
# What a customer writes into wp-config.php is run, and may never end. Nobody else waits for it.
printf '<?php while (true) sleep(1);\nrequire_once ABSPATH . "wp-settings.php";\n' > "$P/wp-config.php"; chown ali:ali "$P/wp-config.php"; g cache on redis --memory 64 --user ali@lab.test > /root/slow 2>&1 & W=$!; sleep 4
ok fast-no-waiting "" timeout 20 gockpit accounts pause veli@lab.test; g accounts resume veli@lab.test >/dev/null; kill -0 $W 2>/dev/null || no "the endless file was not run at all"; wait $W; ok fast-endless Done. cat /root/slow; rm -f "$P/wp-config.php"
bad fast-much g cache on redis --memory 99999 --user ali@lab.test; bad fast-other g cache on redis --user ali@lab.test --as veli@lab.test
ok fast-off Done. g cache off redis --user ali@lab.test; ok fast-off2 Done. g cache off memcached --user ali@lab.test; [ -e $R ] || [ -e /etc/systemd/system/gockpit-redis-ali.service ] && no "the Redis is still there"; grep -rq REDIS_URL /etc/gockpit/sites/*/env && no "sites still look for the Redis"
bad fast-wp-off g run wp.lab.test "wp --path=public config get WP_REDIS_PATH"; ok fast-wp-lives "WordPress" curl -skL --resolve wp.lab.test:443:127.0.0.1 https://wp.lab.test/
g accounts add gecici@lab.test --role customer --account gecici >/dev/null; ok fast-new Done. g cache on redis --user gecici@lab.test; ok fast-new-there PONG as gecici redis-cli -s /run/gockpit-redis/gecici/redis.sock ping
ok fast-removed "" g accounts remove gecici@lab.test --yes; ls /etc/systemd/system/gockpit-redis-gecici.service /run/gockpit-redis/gecici >/dev/null 2>&1 && no "the Redis of a removed account is still there"
