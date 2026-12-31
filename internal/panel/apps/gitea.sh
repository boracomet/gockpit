# needs says it in plain words before Gitea stops with its own.
needs() {
	have=$(git version | sed 's/[^0-9]*\([0-9]*\.[0-9]*\).*/\1/')
	[ "$(printf '%s\n' "$1" "$have" | sort -V | head -n 1)" = "$1" ] || { echo "Gitea needs Git $1. The system of this server has $have; Debian 13 and Ubuntu 24.04 have a new one." >&2; exit 1; }
}
install() {
	needs 2.43
	binary
	kind=sqlite3
	case $DBTYPE in mariadb) kind=mysql ;; postgresql) kind=postgres ;; esac
	key=$(app/program generate secret SECRET_KEY)
	token=$(app/program generate secret INTERNAL_TOKEN)
	jwt=$(app/program generate secret JWT_SECRET)
	{
		echo "APP_NAME = $TITLE"
		echo "RUN_MODE = prod"
		echo "WORK_PATH = $S/data"
		echo "[server]"
		echo "HTTP_ADDR = 127.0.0.1"
		echo "HTTP_PORT = $SPORT"
		echo "ROOT_URL = $URL/"
		echo "DOMAIN = $HOST"
		echo "DISABLE_SSH = true"
		echo "[database]"
		echo "DB_TYPE = $kind"
		echo "PATH = $S/data/gitea.db"
		echo "HOST = 127.0.0.1:$([ $kind = postgres ] && echo 5432 || echo 3306)"
		echo "NAME = $DBNAME"
		echo "USER = $DBNAME"
		echo "PASSWD = \`$DBPASS\`"
		echo "[security]"
		echo "INSTALL_LOCK = true"
		echo "SECRET_KEY = $key"
		echo "INTERNAL_TOKEN = $token"
		echo "[oauth2]"
		echo "JWT_SECRET = $jwt"
		echo "[service]"
		echo "DISABLE_REGISTRATION = true"
		echo "[session]"
		echo "COOKIE_SECURE = true"
		echo "[log]"
		echo "LEVEL = Warn"
	} | private app.ini
	quiet app/program --config app.ini migrate
	quiet app/program --config app.ini admin user create --admin --username "$ADMIN" --password "$(dice)" --email "$EMAIL" --must-change-password=false
	password
}
version() { cd "$S" && app/program --version | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1; }
update() {
	needs 2.43
	binary
	app/program --config app.ini migrate
}
# Its own command takes a password only where everybody can read it.
password() {
	cd "$S"
	t='"user"'
	case $DBTYPE in
	mariadb) t='`user`' ;;
	postgresql) ;;
	*)
		echo "UPDATE user SET passwd_hash_algo = 'bcrypt' WHERE name = $(sqlq "$ADMIN");" | sqlite data/gitea.db
		other data/gitea.db user passwd name "$ADMIN"
		return
		;;
	esac
	echo "UPDATE $t SET passwd = $(sqlq "$(bcrypt)"), passwd_hash_algo = 'bcrypt' WHERE name = $(sqlq "$ADMIN");" >"$T/q"
	sql "$T/q"
}
