#!/bin/sh
# ci.sh: what .github/workflows/ci.yml does, on this computer. With "real" it also tries whole servers in containers:
#   scripts/ci.sh
#   scripts/ci.sh real debian:12 debian:13 ubuntu:22.04 ubuntu:24.04
set -e
cd "$(dirname "$0")/.."
export GOFLAGS=-tags=nomsgpack
if [ "$1" != real ]; then
	test -z "$(gofmt -l . | tee /dev/stderr)"
	go vet ./... & a=$!
	GOOS=linux go vet ./... & b=$!
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./... & c=$!
	go test -race -timeout 10m ./... & d=$!
	for p in $a $b $c $d; do wait $p; done
	for arch in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o dist/gockpit-linux-$arch ./cmd/gockpit; done
	echo "all good"
	exit
fi
shift
bad=0
for system in "$@"; do
	name=gkci-$(echo "$system" | tr -cd 'a-z0-9')
	docker rm -f "$name" >/dev/null 2>&1 || true
	scripts/lab/up.sh "$name" "$system"
	if docker exec "$name" bash /root/lab/check.sh >"dist/$name.log" 2>&1; then echo "$system: all good"; docker rm -f "$name" >/dev/null; else bad=1; echo "$system: see dist/$name.log"; grep '^BAD' "dist/$name.log" | cut -c1-300; fi
done
exit $bad
