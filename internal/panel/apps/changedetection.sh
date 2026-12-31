install() {
	add
	password
}
add() {
	cd "$S"
	quiet pip install --disable-pip-version-check -q "changedetection.io==$VERSION"
	mkdir -p data
}
password() {
	cd "$S"
	P=$PASS python -c 'import base64, hashlib, os; s = os.urandom(32); print("SALTED_PASS=" + base64.b64encode(s + hashlib.pbkdf2_hmac("sha256", os.environ["P"].encode(), s, 100000)).decode())' >"$T/pass"
	{
		cat "$T/pass"
		echo "BASE_URL=$URL"
		echo "USE_X_SETTINGS=1"
		echo "DISABLE_VERSION_CHECK=true"
	} | private app.env
}
version() { cd "$S" && python -c "from importlib.metadata import version; print(version('changedetection.io'))"; }
update() { add; }
moved() { venv; sed -i "s|^BASE_URL=.*|BASE_URL=$URL|" "$S/app.env"; }
