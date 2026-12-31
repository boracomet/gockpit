#!/bin/bash
# pair.sh: two servers in containers that send mail to each other and never to anybody else.
#   scripts/lab/pair.sh up gkmail12 debian:12 gkmail13 debian:13   sets both up
#   scripts/lab/pair.sh check gkmail12 gkmail13 [PART...]          uses their mail like people do; parts: check spam limits ways lists
#   scripts/lab/pair.sh down gkmail12 gkmail13                     removes them
# The domains are bir.test on the first and iki.test on the second one. Certificates come from Pebble, the test server of
# Let's Encrypt, which runs in each container.
cd "$(dirname "$0")/../.." || exit 1
do=$1; shift
net=gkmail

prepare() { # NAME IMAGE DOMAIN
	scripts/lab/up.sh "$1" "$2" --network $net --hostname "panel.$3" >/dev/null || return 1
	docker exec "$1" bash /root/lab/pair-setup.sh "$3" > "dist/$1.log" 2>&1 && echo "$1 is ready" || { echo "$1 failed, see dist/$1.log"; return 1; }
}

case $do in
up)
	docker network inspect $net >/dev/null 2>&1 || docker network create $net >/dev/null
	prepare "$1" "$2" bir.test & a=$!
	prepare "$3" "$4" iki.test & b=$!
	wait $a && wait $b || exit 1
	;;
check)
	A=$1 B=$2; shift 2
	[ $# = 0 ] && set -- check spam limits ways lists
	ip() { docker inspect -f "{{(index .NetworkSettings.Networks \"$net\").IPAddress}}" "$1"; }
	for c in $A $B; do docker cp -q scripts/lab/. "$c:/root/lab"; done
	docker exec "$A" bash /root/lab/pair-names.sh iki.test "$(ip "$B")"
	docker exec "$B" bash /root/lab/pair-names.sh bir.test "$(ip "$A")"
	fails=$(mktemp); export fails A B; ipA=$(ip "$A") ipB=$(ip "$B")
	. scripts/lab/pair-lib.sh
	# Wrong passwords belong to the tries, and who has too many of them is locked out for an hour.
	a gockpit firewall unban "$ipB" --en >/dev/null 2>&1; b gockpit firewall unban "$ipA" --en >/dev/null 2>&1
	for x in "$@"; do . "scripts/lab/pair-$x.sh"; done
	[ -s "$fails" ] && { echo; echo "not good:"; cat "$fails"; rm "$fails"; exit 1; }
	rm "$fails"; echo "all good"
	;;
down) docker rm -f "$@" >/dev/null; docker network rm $net >/dev/null ;;
*) sed -n 2,7p "$0"; exit 1 ;;
esac
