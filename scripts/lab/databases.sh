# databases.sh: the parts of check.sh about databases. check.sh reads it, the website and the customer it uses are there by then.

part "the panel's own data"
own() { stat -c '%U %a' /var/lib/gockpit/database; }
ok own-file SQLite g database
ok own-to-postgres "PostgreSQL" g database move postgres; ok own-place "PostgreSQL" g database; ok own-secret "gockpit 600" own
ok own-people ali@lab.test g accounts; ok own-writes "" g cron add st.lab.test "0 3 * * *" "echo moved"
[ -e /var/lib/gockpit/panel.db ] && no "the old file is still in use"; ls /var/lib/gockpit/panel-2*.db >/dev/null 2>&1 || no "there is no copy of the old data"
bad own-stranger setpriv --reuid ali --regid ali --clear-groups psql -h /var/run/postgresql gockpit -c "select 1"; ok own-root 1 setpriv --reuid gockpit --regid gockpit --clear-groups psql -h /var/run/postgresql gockpit -c "select 1"
bad own-wrong g database move postgres://x:y@127.0.0.1:1/x; ok own-still "PostgreSQL" g database
ok own-back SQLite g database move sqlite; ok own-kept "echo moved" g cron

part "mysql and mongodb"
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
ok own-backup Done. g backup php.lab.test; K=$(ls -d /var/backups/gockpit/ali/*/2* | while read b; do ls "$b" | grep -q "mysql-ali_magaza" && basename "$b"; done | tail -1); [ -n "$K" ] || no "MySQL is not in the backup"
q ali_magaza "update t set b='bozuk'" >/dev/null; q ali_sepet "db.t.updateMany({}, {\$set: {b: 'bozuk'}})" >/dev/null
ok own-restore Done. g restore php.lab.test "$K" --yes --databases; ok my-restored kiraz q ali_magaza "select * from v"; ok mongo-restored kiraz q ali_sepet "db.t.findOne()"
bad own-remove g software remove mysql --yes; bad own-remove2 g software remove mongodb --yes
ok my-remove "" g databases remove veli_kasa --yes; ok mongo-remove "" g databases remove veli_defter --yes
# An older version, as far as the panel knows: the newer one takes its place and finds the data
O=/opt/gockpit/mongodb; N=$(readlink $O/current); mv $O/$N $O/9.0.1; ln -sfn 9.0.1 $O/current; systemctl restart gockpit-mongodb
ok own-news 9.0.1 g updates look; ok own-newer Done. g updates install --safety; ok own-newest "$N" readlink $O/current; ok own-old-data kiraz q ali_sepet "db.t.findOne()"; [ -e $O/9.0.1 ] && no "the old version is still there"
ss -ltnH | grep -E ':(3307|27017|33060) ' | grep -vq 127.0.0.1 && no "a database listens to the whole world"
