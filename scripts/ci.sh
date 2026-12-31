#!/bin/sh
# ci.sh: what .github/workflows/ci.yml does, on this computer. With "real" it also tries whole servers in containers:
#   scripts/ci.sh
#   scripts/ci.sh real debian:12 debian:13 ubuntu:22.04 ubuntu:24.04
set -e
cd "$(dirname "$0")/.."
export GOFLAGS=-tags=nomsgpack
if [ "$1" != real ]; then
	test -z "$(git ls-files -co --exclude-standard '*.go' | xargs gofmt -l | tee /dev/stderr)"
	go vet ./... & a=$!
	GOOS=linux go vet ./... & b=$!
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./... & c=$!
	go test -race -timeout 25m ./... & d=$!
	bad=0; for p in $a $b $c $d; do wait $p || bad=1; done; [ $bad = 0 ] # all of them get to finish, so that one run shows everything
	# The panel's own database can be PostgreSQL too. GOCKPIT_TEST_DATABASE names a server for the tests, else Docker brings one.
	if [ -z "$GOCKPIT_TEST_DATABASE" ] && command -v docker >/dev/null; then
		box=$(docker run -d --rm -e POSTGRES_PASSWORD=postgres -p 127.0.0.1::5432 postgres:17-alpine)
		trap 'docker stop -t 1 "$box" >/dev/null' EXIT
		until docker exec "$box" pg_isready -qh 127.0.0.1; do sleep 0.5; done
		export GOCKPIT_TEST_DATABASE="postgres://postgres:postgres@$(docker port "$box" 5432 | head -1)/postgres"
	fi
	if [ -n "$GOCKPIT_TEST_DATABASE" ]; then go test -count=1 -timeout 10m $(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./...); else echo "no PostgreSQL here, so nothing was tested with it"; fi
	for arch in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o dist/gockpit-linux-$arch ./cmd/gockpit; done
	echo "all good"
	exit
fi
shift
bad=0
for system in "$@"; do
	name=gkci-$(echo "$system" | tr -cd 'a-z0-9')
	docker rm -f "$name" "$name-more" >/dev/null 2>&1 || true
	docker volume rm "$name-home" >/dev/null 2>&1 || true
	# Two servers beside each other: one gets everything, the other the disk limits and the settings behind each web server.
	scripts/lab/up.sh "$name" "$system"
	scripts/lab/up.sh "$name-more" "$system" -v "$name-home:/home"
	docker exec "$name" bash /root/lab/check.sh >"dist/$name.log" 2>&1 & a=$!
	docker exec "$name-more" bash -c 'bash /root/lab/version.sh; a=$?; bash /root/lab/disk.sh || a=1; bash /root/lab/visitors.sh nginx apache openlitespeed || a=1; KINDS=st bash /root/lab/gate.sh nginx apache openlitespeed || a=1; bash /root/lab/rules.sh nginx nginx+apache nginx+openlitespeed || a=1; bash /root/lab/mcp.sh || a=1; bash /root/lab/terminal.sh || a=1; bash /root/lab/dns.sh || a=1; bash /root/lab/team.sh || a=1; bash /root/lab/whmcs.sh || a=1; bash /root/lab/scan.sh || a=1; bash /root/lab/files.sh || a=1; bash /root/lab/traffic.sh nginx apache openlitespeed || a=1; bash /root/lab/http3.sh nginx nginx+apache nginx+openlitespeed apache openlitespeed || a=1; bash /root/lab/takeover.sh nginx apache || a=1; bash /root/lab/cloudflare.sh nginx apache openlitespeed || a=1; bash /root/lab/behind.sh nginx apache openlitespeed || a=1; bash /root/lab/vpn.sh || a=1; bash /root/lab/load.sh || a=1; QUICK=1 bash /root/lab/watch.sh || a=1; exit $a' >"dist/$name-more.log" 2>&1 & b=$!
	for x in "$name $a" "$name-more $b"; do
		n=${x% *}
		if wait "${x#* }"; then
			echo "$system: all good, $(grep -c '^ok' "dist/$n.log") checks"
			docker rm -f "$n" >/dev/null
			[ "$n" = "$name" ] || docker volume rm "$name-home" >/dev/null
		else
			bad=1; echo "$system: see dist/$n.log"; grep '^BAD' "dist/$n.log" | cut -c1-300
		fi
	done
done
exit $bad
