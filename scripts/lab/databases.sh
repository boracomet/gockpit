# databases.sh: the parts of check.sh about databases. check.sh reads it, the website and the customer it uses are there by then.

part "the panel's own data"
own() { stat -c '%U %a' /var/lib/gockpit/database; }
ok own-file SQLite g database
ok own-to-postgres "PostgreSQL" g database move postgres; ok own-place "PostgreSQL" g database; ok own-secret "gockpit 600" own
ok own-people ali@lab.test g accounts; ok own-writes "" g cron add st.lab.test "0 3 * * *" "echo moved"
[ -e /var/lib/gockpit/panel.db ] && no "the old file is still in use"; ls /var/lib/gockpit/panel-2*.db >/dev/null 2>&1 || no "there is no copy of the old data"
bad own-stranger g run php.lab.test psql -h /var/run/postgresql gockpit -c "select 1"
bad own-wrong g database move postgres://x:y@127.0.0.1:1/x; ok own-still "PostgreSQL" g database
ok own-back SQLite g database move sqlite; ok own-kept "echo moved" g cron
