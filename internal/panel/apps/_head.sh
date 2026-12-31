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

get() { curl -fsSL --proto '=https' --retry 3 --connect-timeout 20 -o "$2" "$1"; }

# program fetches the file of this release, checks it against what its maker publishes, and unpacks it into $NEW.
program() {
	f=${FILE%%\?*}
	f=$T/${f##*/}
	case $f in */tar.gz) f=$T/file.tar.gz ;; esac
	get "$FILE" "$f"
	case $SUM in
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
	cp -a "$NEW/." "$1/"
	rm -rf "$NEW"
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
	find "$d" -mindepth 1 -maxdepth 1 ! -name .home -exec rm -rf {} +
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
sql() {
	if [ "$DBTYPE" = postgresql ]; then
		PGPASSWORD=$DBPASS psql -X -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -U "$DBNAME" "$DBNAME" <"$1" >/dev/null
	else
		MYSQL_PWD=$DBPASS mariadb --no-defaults --user="$DBNAME" --host=localhost "$DBNAME" <"$1"
	fi
}

# back FILE is how PHP pages come back in front of the pages of a program: every address that is no file opens index.php.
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

moved() { echo "this program cannot be copied" >&2; exit 1; }
password() { echo "this program sets passwords itself" >&2; exit 1; }
login() { echo "no" >&2; exit 1; }
