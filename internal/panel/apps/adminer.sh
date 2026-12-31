install() {
	program
	mkdir -p "$AT"
	mv "$NEW/program" "$AT/index.php"
	chmod 644 "$AT/index.php"
}
version() { sed -n 's/.*@version \([0-9.]*\).*/\1/p' "$AT/index.php" | head -n 1; }
update() { install; }
moved() { :; }
