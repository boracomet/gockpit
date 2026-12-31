#!/bin/sh
# release.sh: builds a version of the panel for both kinds of processor and signs it. Nothing is published here.
#   scripts/release.sh 0.2.0 notes.json [safety]
# notes.json says what is new: {"en": "…", "tr": "…"}. The private key lies outside of the project: RELEASE_KEY names its file.
# The first time: go run ./cmd/release key FILE, and what it shows goes into internal/release/key.pem.
set -eu
cd "$(dirname "$0")/.."
version=$1; notes=$(cd "$(dirname "$2")" && pwd)/$(basename "$2"); safety=${3:-}
echo "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "▲ a version looks like 0.2.0"; exit 1; }
: "${RELEASE_KEY:?names the file of the private key}"
grep -q "PUBLIC KEY" internal/release/key.pem || { echo "▲ internal/release/key.pem is empty: servers would not believe this version"; exit 1; }
[ -n "${DIRTY:-}" ] || [ -z "$(git status --porcelain)" ] || { echo "▲ there are changes that are not committed"; exit 1; }
out=dist/release-$version
[ ! -e "$out" ] || { echo "▲ $out is there already"; exit 1; }
mkdir -p "$out"
for arch in amd64 arm64; do
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags nomsgpack -trimpath -ldflags "-s -w -X github.com/boracomet/gockpit/internal/brand.Version=$version" -o "$out/gockpit-linux-$arch" ./cmd/gockpit
done
go run -tags nomsgpack ./cmd/release sign "$RELEASE_KEY" "$version" "$out" $safety <"$notes"
sed -e "/^KEY$/{" -e "r internal/release/key.pem" -e "d" -e "}" scripts/install.sh >"$out/install.sh"
cp NOTICE "$out/"
go list -tags nomsgpack -deps -f '{{with .Module}}{{if .Version}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/gockpit | sort -u | while read -r name v dir; do
	for f in "$dir"/LICENSE* "$dir"/COPYING* "$dir"/NOTICE*; do
		[ ! -f "$f" ] || { printf '\n==== %s %s, %s ====\n\n' "$name" "$v" "$(basename "$f")"; cat "$f"; }
	done
done >"$out/LICENSES.txt"
{ printf '\n==== Go ====\n\n'; cat "$(go env GOROOT)/LICENSE"; } >>"$out/LICENSES.txt"
ls -l "$out"
