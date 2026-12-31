#!/bin/sh
# Puts Gockpit on an empty server: Debian 12 or 13, Ubuntu 22.04 or 24.04.
#
#   curl -fsSLO https://github.com/boracomet/gockpit/releases/latest/download/install.sh && sh install.sh
#
# It fetches the program, checks its signature with the key below and starts "gockpit setup". Words behind it go along,
# for instance: sh install.sh --email you@example.com
set -eu
from=${GOCKPIT_FROM:-https://github.com/boracomet/gockpit/releases/latest/download}

stop() { printf '▲ %s\n' "$1" >&2; exit 1; }

# The whole script stands in a function, so that a download that broke off does nothing.
main() {
	[ "$(id -u)" = 0 ] || stop "Run this as root. / Bunu root olarak çalıştırın."
	. /etc/os-release
	case "$ID:$VERSION_ID" in
	debian:12 | debian:13 | ubuntu:22.04 | ubuntu:24.04) ;;
	*) stop "This needs Debian 12 or 13, or Ubuntu 22.04 or 24.04. / Debian 12 ya da 13, ya da Ubuntu 22.04 ya da 24.04 gerekir." ;;
	esac
	case "$(uname -m)" in
	x86_64) file=gockpit-linux-amd64 ;;
	aarch64) file=gockpit-linux-arm64 ;;
	*) stop "This processor is not supported. / Bu işlemci desteklenmiyor." ;;
	esac
	if ! command -v curl >/dev/null || ! command -v openssl >/dev/null; then
		apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends curl openssl ca-certificates
	fi
	dir=$(mktemp -d)
	trap 'rm -r "$dir"' EXIT
	cat >"$dir/key.pem" <<'END'
KEY
END
	grep -q "PUBLIC KEY" "$dir/key.pem" || stop "This script has no key yet. Take the one that belongs to a release. / Bu betikte henüz anahtar yok. Bir sürümle gelen betiği kullanın."
	for f in release.json release.sig "$file"; do
		curl -fsSL --retry 3 -o "$dir/$f" "$from/$f" || stop "$f could not be fetched. / $f alınamadı."
	done
	openssl pkeyutl -verify -pubin -inkey "$dir/key.pem" -rawin -in "$dir/release.json" -sigfile "$dir/release.sig" >/dev/null 2>&1 ||
		stop "The signature is not right. Nothing was installed. / İmza doğru değil. Hiçbir şey kurulmadı."
	want=$(sed -n "s/^ *\"$file\": \"\([0-9a-f]\{64\}\)\",*\$/\1/p" "$dir/release.json")
	[ -n "$want" ] && [ "$(sha256sum "$dir/$file" | cut -d' ' -f1)" = "$want" ] ||
		stop "The program is not the one that was signed. Nothing was installed. / Program imzalanan program değil. Hiçbir şey kurulmadı."
	chmod 755 "$dir/$file"
	"$dir/$file" setup "$@"
}
main "$@"
