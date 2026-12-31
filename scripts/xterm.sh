#!/bin/sh
# Fetches xterm.js again, checks the packages against the sha512 published on npm, and puts the four files in place.
# For a newer version: change the versions and sums here, the folder in _term.html, term.js and NOTICE, and the test
# TestXterm. The folder has the version in its name because browsers keep these files for a year.
set -eu
cd "$(dirname "$0")/.."
to=internal/web/static/xterm-6.0.0
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

take() { # name, address, sha512 as npm shows it
	curl -fsSL -o "$tmp/$1.tgz" "https://registry.npmjs.org/$2"
	got=$(openssl dgst -sha512 -binary "$tmp/$1.tgz" | openssl base64 -A)
	[ "$got" = "$3" ] || { echo "$1 is not the published package" >&2; exit 1; }
	mkdir "$tmp/$1"
	tar -xzf "$tmp/$1.tgz" -C "$tmp/$1"
}

take xterm @xterm/xterm/-/xterm-6.0.0.tgz TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg==
take fit @xterm/addon-fit/-/addon-fit-0.11.0.tgz jYcgT6xtVYhnhgxh3QgYDnnNMYTcf8ElbxxFzX0IZo+vabQqSPAjC3c1wJrKB5E19VwQei89QCiZZP86DCPF7g==
mkdir -p "$to"
cp "$tmp/xterm/package/lib/xterm.mjs" "$tmp/xterm/package/css/xterm.css" "$tmp/xterm/package/LICENSE" "$tmp/fit/package/lib/addon-fit.mjs" "$to/"
chmod 644 "$to"/*
echo "xterm.js is in $to"
