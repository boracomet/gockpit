# Everything here runs as the customer, inside the sandbox of the site. The first lines of the input are the values.
set -e
umask 022
S=$PWD
T=$S/.home/.app
rm -rf "$T"
mkdir -p "$T"
trap 'rm -rf "$T"' EXIT
HOST=${URL#https://}
HOST=${HOST%%/*}
SUB=${URL#https://$HOST} # /blog, or nothing
AT=$S/$ROOT
DBHOST=localhost
[ "$DBTYPE" != postgresql ] || DBHOST=127.0.0.1
SPORT=${PORT:-0} # where the web server asks a program that answers by itself

# php keeps its sessions where a script may write.
php() { command php -d session.save_path="$T" "$@"; }

# quiet COMMAND… says something only when the command fails.
quiet() { "$@" >"$T/said" 2>&1 || { tail -n 25 "$T/said" >&2; return 1; }; }

get() { curl -fsSL --proto '=https' --retry 3 --connect-timeout 20 -o "$2" "$1"; }

# program fetches the file of this release, checks it against what its maker publishes, and unpacks it into $NEW.
program() {
	f=${FILE%%\?*}
	f=$T/${f##*/}
	case $f in */tar.gz) f=$T/file.tar.gz ;; esac
	get "$FILE" "$f"
	case $SUM in
	sha256:https:*)
		get "${SUM#*:}" "$T/sum"
		echo "$(cut -c1-64 "$T/sum" | head -n 1)  $f" | sha256sum -c --quiet -
		;;
	sha256:*) echo "${SUM#*:}  $f" | sha256sum -c --quiet - ;;
	sha512:*) echo "${SUM#*:}  $f" | sha512sum -c --quiet - ;;
	md5:*) echo "${SUM#*:}  $f" | md5sum -c --quiet - ;;
	gpg:*)
		get "${SUM#gpg:}" "$T/sig"
		get "$1" "$T/keys"
		mkdir -m 700 "$T/gpg"
		gpg --homedir "$T/gpg" --batch --no-autostart --quiet --dearmor -o "$T/ring" "$T/keys"
		gpgv --keyring "$T/ring" "$T/sig" "$f" 2>"$T/said" || { cat "$T/said" >&2; exit 1; }
		;;
	*)
		echo "no published sum" >&2
		exit 1
		;;
	esac
	NEW=$T/new
	mkdir "$NEW"
	case $f in
	*.zip) unzip -q "$f" -d "$NEW" ;;
	*.tar.bz2) bzip2 -dc "$f" | tar xf - -C "$NEW" --no-same-owner ;;
	*.tar.gz | *.tgz | *.tar.xz | *.tar) tar xf "$f" -C "$NEW" --no-same-owner ;;
	*.xz) xz -dc "$f" >"$NEW/program" && chmod 755 "$NEW/program" ;;
	*.gz) gzip -dc "$f" >"$NEW/program" && chmod 755 "$NEW/program" ;;
	*) cp "$f" "$NEW/program" && chmod 755 "$NEW/program" ;;
	esac
	rm "$f"
	# Many archives have one folder around everything.
	one=$(ls -A "$NEW")
	if [ "$(echo "$one" | wc -l)" = 1 ] && [ -d "$NEW/$one" ]; then
		mv "$NEW/$one" "$T/in"
		rmdir "$NEW"
		mv "$T/in" "$NEW"
	fi
}

# put lays the new files into a folder. What has the same name is written over.
put() {
	mkdir -p "$1"
	for x in "$NEW"/* "$NEW"/.[!.]*; do
		if [ ! -e "$x" ] && [ ! -L "$x" ]; then continue; fi
		to=$1/${x##*/}
		if [ -d "$x" ] && [ ! -L "$x" ] && [ -e "$to" ]; then cp -a "$x/." "$to/"; else rm -rf "$to" && mv "$x" "$to"; fi
	done
	rm -rf "$NEW"
	chmod -R o-w "$1" # some archives let everybody write
}

# added DIR…: plugins and themes people added, which the new release does not have, come along.
added() {
	for d; do
		mkdir -p "$NEW/$d"
		for x in "$AT/$d"/*; do
			if [ -e "$x" ] && [ ! -e "$NEW/$d/${x##*/}" ]; then cp -a "$x" "$NEW/$d/"; fi
		done
	done
}

# renew DIR KEPT…: the new files take the place of the old ones, apart from what people made and what belongs to others.
renew() {
	d=$1
	shift
	for o in $OTHERS; do
		case $S/$o in "$d"/*) set -- "$@" "$(echo "$S/$o" | cut -c$((${#d} + 2))-)" ;; esac
	done
	for k; do
		for x in "$d"/$k; do
			if [ -e "$x" ] || [ -L "$x" ]; then
				to=$NEW/${x#"$d"/}
				rm -rf "$to"
				mkdir -p "$(dirname "$to")"
				mv "$x" "$to"
			fi
		done
	done
	find "$d" -mindepth 1 -maxdepth 1 ! -name .home ! -name .pictures -exec rm -rf {} +
	put "$d"
}

# change FILE 's/…/…/' is sed that keeps the file private.
change() {
	f=$1
	shift
	cp -p "$f" "$T/change"
	sed "$@" "$f" >"$T/change"
	cat "$T/change" >"$f"
}

# phpq writes a value as text for a PHP file.
phpq() { VALUE=$1 php -r 'echo var_export(getenv("VALUE"), true);'; }

# sql FILE plays statements into the database of the program.
# sql runs a file in the database of the program. Later on the password is known to the program only; then the panel runs it.
sql() {
	if [ -z "$DBPASS" ]; then
		echo '=====sql====='
		cat "$1"
	elif [ "$DBTYPE" = postgresql ]; then
		PGPASSWORD=$DBPASS psql -X -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -U "$DBNAME" "$DBNAME" <"$1" >/dev/null
	else
		MYSQL_PWD=$DBPASS mariadb --no-defaults --user="$DBNAME" --host=localhost "$DBNAME" <"$1"
	fi
}

# web FILE [QUERY] runs a page of an installer as if a browser had sent the form, so that nobody else can reach it.
# The form comes in as lines name=value.
web() {
	cat >"$T/form"
	cat >"$T/web.php" <<'END'
<?php
$_SERVER += ['x' => 0];
$_SERVER = array_merge($_SERVER, ['REQUEST_METHOD' => 'POST', 'HTTP_HOST' => getenv('W_HOST'), 'SERVER_NAME' => getenv('W_HOST'), 'SERVER_PORT' => '443', 'HTTPS' => 'on', 'SERVER_PROTOCOL' => 'HTTP/1.1', 'REMOTE_ADDR' => '127.0.0.1', 'HTTP_USER_AGENT' => 'Mozilla/5.0', 'HTTP_ACCEPT_LANGUAGE' => 'en', 'SERVER_SOFTWARE' => 'Apache', 'QUERY_STRING' => getenv('W_QUERY'), 'DOCUMENT_ROOT' => substr(getenv('W_AT'), 0, strlen(getenv('W_AT')) - strlen(getenv('W_SUB')))]);
$_SERVER['SCRIPT_NAME'] = $_SERVER['PHP_SELF'] = getenv('W_SUB') . '/' . getenv('W_FILE');
$_SERVER['REQUEST_URI'] = $_SERVER['SCRIPT_NAME'] . (getenv('W_QUERY') ? '?' . getenv('W_QUERY') : '');
$_SERVER['SCRIPT_FILENAME'] = $_SERVER['PATH_TRANSLATED'] = getenv('W_AT') . '/' . getenv('W_FILE');
parse_str(getenv('W_QUERY'), $_GET);
foreach (file(getenv('W_FORM'), FILE_IGNORE_NEW_LINES) as $_line) {
	[$_name, $_value] = explode('=', $_line, 2) + ['', ''];
	parse_str($_name . '=' . urlencode($_value), $_one);
	$_POST = array_replace_recursive($_POST, $_one);
}
$_REQUEST = $_GET + $_POST;
unset($_line, $_name, $_value, $_one);
chdir(dirname($_SERVER['SCRIPT_FILENAME']));
require $_SERVER['SCRIPT_FILENAME'];
END
	W_FILE=$1 W_QUERY=$2 W_HOST=$HOST W_SUB=$SUB W_AT=$AT W_FORM=$T/form php -d max_execution_time=0 -d display_errors=0 -d session.use_cookies=0 "$T/web.php" >"$T/page" 2>&1 || { tail -c 1500 "$T/page" >&2; return 1; }
}

# crypt gives the usual hash of the new password.
crypt() { P=$PASS php -r 'echo password_hash(getenv("P"), PASSWORD_BCRYPT);'; }

# quoted writes a value as text for the database.
quoted() { sqlq "$1"; }
sqlq() { printf "'%s'" "$(printf %s "$1" | sed -e "s|\\\\|\\\\\\\\|g" -e "s|'|''|g")"; }

# front DIR lets index.php answer every address that is no file.
front() {
	cat >"$1/.htaccess" <<END
<IfModule mod_rewrite.c>
RewriteEngine On
RewriteBase $SUB/
RewriteRule ^index\.php\$ - [L]
RewriteCond %{REQUEST_FILENAME} !-f
RewriteCond %{REQUEST_FILENAME} !-d
RewriteRule . $SUB/index.php [L]
</IfModule>
END
}

# inside runs PHP from the input within a program that is made with Laravel.
inside() {
	{
		echo '<?php require getcwd() . "/vendor/autoload.php"; $app = require getcwd() . "/bootstrap/app.php"; $app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();'
		cat
	} >"$T/inside.php"
	EMAIL=$EMAIL PASS=$PASS ADMIN=$ADMIN TITLE=$TITLE quiet php "$T/inside.php"
}

# sqlite runs SQL from the input in a file, with the Python that every server has.
sqlite() { /usr/bin/python3 -I -c 'import sqlite3, sys; c = sqlite3.connect(sys.argv[1]); c.executescript(sys.stdin.read()); c.commit()' "$1"; }

# mailer FILE makes a sendmail for programs that know only that.
mailer() {
	printf '#!/bin/sh\nexec %s "$@"\n' "$MAILER" >"$1"
	chmod 755 "$1"
}

# up COMMAND starts the program for a moment, so that the script can talk to it at $HERE. down ends it.
up() {
	HERE=http://127.0.0.1:$SPORT
	if curl -s -o /dev/null --max-time 5 "$HERE/"; then
		echo "port $SPORT is taken" >&2 # we would talk to another program
		exit 1
	fi
	PORT=$SPORT sh -c "exec $1" >"$T/ran" 2>&1 &
	RAN=$!
	n=0
	until curl -s -o /dev/null --max-time 5 "$HERE/"; do
		n=$((n + 1))
		if [ $n -gt 120 ] || ! kill -0 "$RAN" 2>/dev/null; then
			tail -n 25 "$T/ran" >&2
			if kill -0 "$RAN" 2>/dev/null; then echo "no answer on port $SPORT after 2 minutes" >&2; else echo "it ended by itself" >&2; fi
			exit 1
		fi
		sleep 1
	done
}
down() {
	kill "$RAN" 2>/dev/null || true
	wait "$RAN" 2>/dev/null || true
}

# binary puts a program that is made for this kind of processor into the folder app.
binary() {
	program
	rm -rf "$S/app"
	mv "$NEW" "$S/app"
	mkdir -p "$S/data"
	cd "$S"
	echo "version=$VERSION" >.version # some do not say it themselves
}

# js writes a value as text for JSON, post PATH sends JSON from the input to the running program.
# nick is a name for people of programs that know their users by the address.
nick() { printf %s "${ADMIN%%@*}" | tr -c 'A-Za-z0-9._-' - | sed -e 's/^.$/&-/' -e 's/^\(.\{30\}\).*/\1/'; }
js() { printf '"%s"' "$(printf %s "$1" | sed 's/[\\"]/\\&/g')"; }
post() {
	cat >"$T/post"
	curl -sS --max-time 60 -o "$T/answer" -w '%{http_code}' -H 'Content-Type: application/json' -H "Origin: $HERE" --data-binary @"$T/post" "$HERE$1" >"$T/code"
	case $(cat "$T/code") in 2*) ;; *) echo "$1: $(cat "$T/code") $(head -c 600 "$T/answer")" >&2; tail -n 10 "$T/ran" >&2; return 1 ;; esac
}

# only the customer reads such a file
private() {
	(umask 077; cat >"$1")
	chmod 600 "$1"
}

# envs FILE: lines NAME=value from the input take the place of those with the same name in a .env file.
envs() {
	cat >"$T/envs"
	F=$1 L=$T/envs php -r '
		$t = file_get_contents(getenv("F"));
		foreach (file(getenv("L"), FILE_IGNORE_NEW_LINES) as $l) {
			[$k, $v] = explode("=", $l, 2) + ["", ""];
			if ($k === "") continue;
			if (preg_match("/[^A-Za-z0-9_.:\/@-]/", $v)) $v = "\"" . addcslashes($v, "\"\\\$") . "\"";
			$t = preg_replace("/^#? ?" . preg_quote($k, "/") . " ?=.*\n?/m", "", $t);
			$t = rtrim($t) . "\n$k=$v\n";
		}
		file_put_contents(getenv("F"), $t);'
}

moved() { echo "this program cannot be copied" >&2; exit 1; }
password() { echo "this program sets passwords itself" >&2; exit 1; }
login() { echo "no" >&2; exit 1; }
state() { :; }
