# datausers.sh: several users for one database, for every kind. databases.sh reads it; it needs the customers ali and veli, php.lab.test, MySQL and MongoDB.

part "several users for one database"
D2=$H/php.lab.test/two.php; cat > $D2 <<'P'
<?php [, $kind, $db, $user, $pass, $do] = $argv; // says what came of it
try {
	if ($kind == 'mongodb') {
		$m = new MongoDB\Driver\Manager('mongodb://127.0.0.1:27017', ['username' => $user, 'password' => $pass, 'authSource' => $db]);
		if ($do == 'write') { $w = new MongoDB\Driver\BulkWrite; $w->insert(['b' => 'ayva']); $m->executeBulkWrite("$db.t", $w); exit('written'); }
		if ($do == 'make') { $w = new MongoDB\Driver\BulkWrite; $w->insert(['b' => 'incir']); $m->executeBulkWrite("$db.yeni", $w); exit('written'); }
		foreach ($m->executeQuery($db . ($do == 'read' ? '.t' : '.' . $do), new MongoDB\Driver\Query([])) as $d) exit('found ' . $d->b);
		exit('nothing');
	}
	$p = new PDO(['mysql' => 'mysql:host=127.0.0.1;port=3307', 'mariadb' => 'mysql:host=localhost', 'postgresql' => 'pgsql:host=127.0.0.1'][$kind] . ";dbname=$db", $user, $pass, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
	if ($do == 'write') { $p->exec("insert into t values ('ayva')"); exit('written'); }
	if ($do == 'make') { $p->exec('create table yeni(b varchar(20))'); $p->exec("insert into yeni values ('incir')"); $p->exec('create view bakis as select b from yeni'); exit('written'); }
	exit('found ' . $p->query('select b from ' . ($do == 'read' ? 't' : $do))->fetchColumn());
} catch (Throwable $e) { fwrite(STDERR, $e->getMessage()); exit(1); }
P
chown ali: $D2; two() { (cd $H/php.lab.test && setpriv --reuid ali --regid ali --init-groups php8.4 two.php "$@"); }
g plans set Starter --databases 40 >/dev/null
word() { sed -n 's/^ *Password:* *//p' | tr -d ' '; }
for k in mariadb mysql postgresql mongodb; do
	n=cok${k:0:5}; d=ali_$n; g databases add $n --engine $k --site php.lab.test >/dev/null
	if [ $k = mongodb ]; then g databases query $d "db.t.insertOne({b: 'kiraz'})" >/dev/null; else g databases query $d "create table t(b varchar(20)); insert into t values ('kiraz')" >/dev/null; fi
	R=$(g databases users add $d oku$n --read | word); A=$(g databases users add $d yaz$n | word); r=ali_oku$n; w=ali_yaz$n
	ok $k-two-read "found kiraz" two $k $d $r "$R" read; bad $k-two-no-write two $k $d $r "$R" write; bad $k-two-no-make two $k $d $r "$R" make
	ok $k-two-write written two $k $d $w "$A" write; ok $k-two-make written two $k $d $w "$A" make
	ok $k-two-sees-new "found incir" two $k $d $r "$R" yeni # what another user made later can be read too
	bad $k-two-elsewhere two $k ali_dene $r "$R" read; bad $k-two-wrong two $k $d $r "${R}x" read; bad $k-two-same g databases users add $d oku$n
	bad $k-two-stranger g databases users $d --as veli@lab.test; bad $k-two-stranger2 g databases users add $d kotu --as veli@lab.test
	# In and out again: the rights stay
	rm -f /root/two.gz; g databases export $d /root/two.gz >/dev/null; [ $k = mongodb ] || g databases query $d "drop view bakis; drop table yeni; drop table t" >/dev/null; ok $k-two-import "" g databases import $d /root/two.gz; ok $k-two-still "found kiraz" two $k $d $r "$R" read; bad $k-two-still-not two $k $d $r "$R" write; ok $k-two-still-writes written two $k $d $w "$A" write
	# What somebody made has to go on working when they have left
	[ $k = mongodb ] || { g databases query $d "drop view bakis; drop table yeni" >/dev/null; ok $k-two-make-again written two $k $d $w "$A" make; }
	ok $k-two-more "" g databases users set $d oku$n --read off; ok $k-two-more-does written two $k $d $r "$R" write
	ok $k-two-less "" g databases users set $d yaz$n --read on; bad $k-two-less-does two $k $d $w "$A" write; ok $k-two-less-reads "found incir" two $k $d $w "$A" yeni
	ok $k-two-password Password g databases password $d --login oku$n; bad $k-two-old two $k $d $r "$R" read
	ok $k-two-gone "" g databases users remove $d yaz$n; bad $k-two-out two $k $d $w "$A" read
	if [ $k = mongodb ]; then ok $k-two-data incir g databases query $d "db.yeni.findOne()"; else ok $k-two-data incir g databases query $d "select * from bakis"; fi # also what the one who left had made
	ok $k-two-drop "" g databases remove $d --yes
done
g plans set Starter --databases 10 >/dev/null
[ -z "$(mariadb -Ne "select user from mysql.global_priv where user like 'ali\\_%cok%'")$(/opt/gockpit/mysql/current/bin/mysql --defaults-file=/etc/gockpit/mysql/root.cnf -Ne "select user from mysql.user where user like 'ali\\_%cok%'")$(cd /; runuser -u postgres -- psql -Atc "select rolname from pg_roles where rolname like 'ali\\_%cok%'")" ] && echo "ok   two-nobody-left" || no "users of deleted databases are left"
