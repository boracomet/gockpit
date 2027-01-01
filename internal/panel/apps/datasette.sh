install() {
	add
	[ -f data/example.db ] || python -c 'import sqlite3; c = sqlite3.connect("data/example.db"); c.execute("create table fruit (name text, colour text)"); c.executemany("insert into fruit values (?, ?)", [("apple", "red"), ("lemon", "yellow"), ("plum", "blue")]); c.commit()'
}
add() {
	cd "$S"
	quiet pip install --disable-pip-version-check -q "datasette==$VERSION"
	mkdir -p data
}
version() { cd "$S" && python -c "from importlib.metadata import version; print(version('datasette'))"; }
update() { add; }
moved() { venv; }
