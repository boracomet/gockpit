#!/bin/sh
# up.sh NAME [IMAGE] [docker options]: a fresh server in a container with the program of this folder in it.
#   scripts/lab/up.sh gklab12 debian:12 -p 127.0.0.1:18443:8443
#   docker exec gklab12 bash /root/lab/check.sh
# Images of containers cannot lie on the overlay of Docker, so containers.sh needs a volume: -v gklab12-home:/home
set -e
cd "$(dirname "$0")/../.."
name=$1; base=${2:-debian:12}; shift; [ $# -gt 0 ] && shift
tag=gklab:$(echo "$base" | tr ':/' '--')
docker build -q -t "$tag" --build-arg "BASE=$base" scripts/lab >/dev/null
mkdir -p dist
arch=$(docker version -f '{{.Server.Arch}}')
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags nomsgpack -trimpath -ldflags "-s -w" -o "dist/gockpit-linux-$arch" ./cmd/gockpit
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/labca-linux-$arch" ./scripts/lab/ca
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/cloudflare-linux-$arch" ./scripts/lab/cloudflare
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/crate-linux-$arch" ./scripts/lab/crate
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/tty-linux-$arch" ./scripts/lab/tty
(cd scripts/lab/http3 && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "../../../dist/http3-linux-$arch" .)
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags nomsgpack -trimpath -ldflags "-s -w -X github.com/boracomet/gockpit/internal/brand.Version=9.0.0" -o "dist/next-linux-$arch" ./cmd/gockpit
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags nomsgpack -trimpath -ldflags "-s -w" -o "dist/release-linux-$arch" ./cmd/release
docker run -d --name "$name" --hostname panel.lab --privileged --cgroupns private --security-opt label=disable --tmpfs /run --tmpfs /run/lock "$@" "$tag" >/dev/null
docker cp -q "dist/gockpit-linux-$arch" "$name:/usr/local/bin/gockpit"
docker cp -q "dist/labca-linux-$arch" "$name:/usr/local/bin/labca"
docker cp -q scripts/lab "$name:/root/lab"
docker cp -q "dist/cloudflare-linux-$arch" "$name:/root/lab/cloudflare-stand-in"
docker cp -q "dist/crate-linux-$arch" "$name:/root/lab/crate-program"
docker cp -q "dist/tty-linux-$arch" "$name:/root/lab/tty-browser"
docker cp -q "dist/http3-linux-$arch" "$name:/root/lab/http3-visitor"
docker cp -q "dist/next-linux-$arch" "$name:/root/lab/next"
docker cp -q "dist/release-linux-$arch" "$name:/root/lab/release"
docker cp -q integrations "$name:/root/lab/integrations"
docker cp -q scripts/install.sh "$name:/root/lab/install.sh"
for _ in 1 2 3 4 5 6 7 8 9 10; do docker exec "$name" systemctl is-system-running 2>/dev/null | grep -q 'running\|degraded' && break; sleep 1; done
echo "$name is up"
