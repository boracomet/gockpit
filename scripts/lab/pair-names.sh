#!/bin/bash
# pair-names.sh DOMAIN ADDRESS: tells the DNS of this server where the other one is. Used by pair.sh.
[ "$(dig +short @127.0.0.1 "$1" MX)" = "10 panel.$1." ] && [ "$(dig +short @127.0.0.1 "panel.$1" | tail -1)" = "$2" ] && exit
gockpit dns add "$1" --en >/dev/null 2>&1
db=$(find /var/lib/gockpit -name '*.db' | head -1)
sqlite3 "$db" "UPDATE zones SET next = 20, records = '[{\"id\":1,\"name\":\"@\",\"type\":\"NS\",\"value\":\"ns1.$1\"},{\"id\":2,\"name\":\"ns1\",\"type\":\"A\",\"value\":\"$2\"},{\"id\":3,\"name\":\"panel\",\"type\":\"A\",\"value\":\"$2\"},{\"id\":7,\"name\":\"mail\",\"type\":\"A\",\"value\":\"$2\"},{\"id\":4,\"name\":\"webmail\",\"type\":\"A\",\"value\":\"$2\"},{\"id\":5,\"name\":\"autoconfig\",\"type\":\"A\",\"value\":\"$2\"},{\"id\":6,\"name\":\"@\",\"type\":\"A\",\"value\":\"$2\"}]' WHERE name = '$1'"
gockpit dns set "$1" @ MX "panel.$1" --prio 10 --en
