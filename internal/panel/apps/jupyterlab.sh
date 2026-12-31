install() {
	add
	password
}
add() {
	cd "$S"
	quiet pip install --disable-pip-version-check -q "jupyterlab==$VERSION"
	mkdir -p work
}
password() {
	cd "$S"
	P=$PASS python -c 'import os; from jupyter_server.auth import passwd; print(passwd(os.environ["P"]))' >"$T/pass"
	private jupyter.py <<-END
		c = get_config()
		c.ServerApp.ip = "127.0.0.1"
		c.ServerApp.open_browser = False
		c.ServerApp.allow_remote_access = True
		c.ServerApp.trust_xheaders = True
		c.ServerApp.root_dir = "$S/work"
		c.IdentityProvider.token = ""
		c.PasswordIdentityProvider.hashed_password = "$(cat "$T/pass")"
	END
}
version() { cd "$S" && python -c "from importlib.metadata import version; print(version('jupyterlab'))"; }
update() { add; }
moved() { venv; sed -i "s|^c.ServerApp.root_dir = .*|c.ServerApp.root_dir = \"$S/work\"|" "$S/jupyter.py"; }
