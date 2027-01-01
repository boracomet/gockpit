#!/bin/bash
# extensions.sh: a program in the menu, and whether its ticket can be checked with nothing but openssl.
. "$(dirname "$0")/lib.sh"
ready
K=$(g extensions add Fatura https://fatura.test/gir --for reseller | grep -oE '[A-Za-z0-9_-]{32,}' | tail -1)
[ -n "$K" ] && echo "ok   added" || no "no secret came with the extension"
ok "in the list" fatura.test g extensions
U=$(g extensions open Fatura); T=${U#*ticket=}; B=${T%.*}
[ "$(printf %s "$B" | openssl dgst -sha256 -hmac "$K" | grep -oE '[0-9a-f]{64}')" = "${T##*.}" ] && echo "ok   the ticket is genuine" || no "the ticket: $U"
ok "at every website" "" g extensions set Fatura --in site
bad "open without a website" g extensions open Fatura
D=$(g sites | grep -oE '[a-z0-9.-]+\.test' | head -1)
T=$(g extensions open Fatura --site $D); T=${T#*ticket=}; B=$(printf %s "${T%.*}" | tr '_-' '/+'); while [ $((${#B} % 4)) != 0 ]; do B=$B=; done
printf %s "$B" | base64 -d | grep -q "\"domain\":\"$D\"" && echo "ok   the ticket names $D" || no "the ticket at $D"
bad "an address without https" g extensions add X http://x.test
ok "switched off" "" g extensions set Fatura --off on
bad "opening it then" g extensions open Fatura
ok "removed" "" g extensions remove Fatura
[ -s $fails ] && { echo; echo "NOT GOOD:"; cat $fails; exit 1; }; echo "all good"
