install() {
	add
	cat >radicale.conf <<-END
		[auth]
		type = htpasswd
		htpasswd_filename = $S/users
		htpasswd_encryption = bcrypt
		[rights]
		type = owner_only
		[storage]
		filesystem_folder = $S/collections
		[logging]
		level = warning
	END
	# The web servers of the panel show no address that begins with a dot, and the page of Radicale has one.
	cat >web.py <<-END
		import os

		os.environ.setdefault("RADICALE_CONFIG", "radicale.conf")
		from radicale import application as radicale


		def application(environ, start_response):
		    path = environ.get("PATH_INFO", "")
		    if path == "/web" or path.startswith("/web/"):
		        environ["PATH_INFO"] = "/." + path[1:]

		    def start(status, headers, *more):
		        return start_response(status, [(k, v.replace("/.web", "/web", 1) if k == "Location" else v) for k, v in headers], *more)

		    return radicale(environ, start)
	END
	password
}
add() {
	cd "$S"
	quiet pip install --disable-pip-version-check -q "radicale[bcrypt]==$VERSION" gunicorn
	mkdir -p collections
}
password() {
	cd "$S"
	touch users
	N=$ADMIN P=$PASS python -c 'import bcrypt, os
n = os.environ["N"]
rest = [l for l in open("users").read().splitlines() if l and l.split(":")[0] != n]
print("\n".join(rest + [n + ":" + bcrypt.hashpw(os.environ["P"].encode(), bcrypt.gensalt()).decode()]))' >"$T/users"
	private users <"$T/users"
}
version() { cd "$S" && python -c "from importlib.metadata import version; print(version('radicale'))"; }
update() { add; }
moved() { venv; sed -i -e "s|^htpasswd_filename = .*|htpasswd_filename = $S/users|" -e "s|^filesystem_folder = .*|filesystem_folder = $S/collections|" "$S/radicale.conf"; }
