install() { binary; }
version() { cd "$S" && app/memos version 2>/dev/null | sed -n 's/^[^0-9]*\([0-9][0-9.]*\).*/\1/p' | head -n 1 | grep . || sed -n 's/^version=//p' .version 2>/dev/null; }
update() { binary; }
moved() { :; }
