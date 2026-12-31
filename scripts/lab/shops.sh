#!/bin/bash
# shops.sh: orders from beginning to end: by hand, with each module for a billing program, and with the libraries for a
# shop of one's own. The billing programs themselves are stand-ins, see integrations/test.
. "$(dirname "$0")/lib.sh"; I=$(cd "$(dirname "$0")" && pwd)/integrations; T=$I/test
ready; P=$(ls /usr/bin/php[0-9]* 2>/dev/null | grep -E '[0-9]$' | tail -1); [ -n "$P" ] || { no "there is no PHP"; exit 1; }
g plans add shsmall --disk 1G --ram 512M --domains 3 --databases 2 >/dev/null; g plans add shbig --disk 2G --ram 512M --domains 9 --databases 2 >/dev/null
export HOST=127.0.0.1 PORT=8443 PACKAGE=shsmall LARGER=shbig
export APP=$(g orders connect whmcs | grep -o 'gp_[A-Za-z0-9]*' | head -1)
export PIN=$(openssl s_client -connect 127.0.0.1:8443 </dev/null 2>/dev/null | openssl x509 -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | base64 | sed 's/^/sha256\/\//')
api() { curl -sk -m 60 -H "Authorization: Bearer $APP" -H 'Content-Type: application/json' -d "${2:-{\}}" "https://127.0.0.1:8443/api/$1"; }

# With WordPress in it, and one click into both.
ok "an order with WordPress" "●" g orders add lab-1 wp@shops.example --package shsmall --domain wp.shops.example --app wordpress --name Ada
ok "it is ready" '"state":"ready"' api show_order '{"order":"lab-1"}'; ok "WordPress is there" wp-content page wp.shops.example /; ok "the letter has its password" "WordPress, password: " g orders show lab-1
ok "again" "●" g orders add lab-1 wp@shops.example --package shsmall --domain wp.shops.example --app wordpress; ok "nothing twice" 1 sh -c 'gockpit accounts | grep -c wp@shops.example'
to=$(api order_link '{"order":"lab-1","open":"files"}' | grep -o 'https:[^"]*word=[^"]*' | head -1); here="https://127.0.0.1:8443/login/link?${to#*\?}"; jar=$(mktemp)
ok "one click" "303 https://127.0.0.1:8443/files" curl -sk -c $jar -o /dev/null -w '%{http_code} %{redirect_url}' "$here"; ok "as the customer" wp@shops.example curl -sk -b $jar -H 'Accept: application/json' https://127.0.0.1:8443/account
ok "and only once" 401 curl -sk -o /dev/null -w '%{http_code}' "$here"; rm -f $jar
ok "one click into WordPress" 'wp.shops.example' g orders link lab-1 --open app
ok "the invoice is not paid" "●" g orders pause lab-1; late "the website is paused" 503 code wp.shops.example /; ok "it is paid" "●" g orders resume lab-1; late "the website is back" 200 code wp.shops.example /
ok "a shop reaches nothing else" 'error' api list_accounts; bad "taking an account over" sh -c "curl -skf -H 'Authorization: Bearer $APP' -H 'Content-Type: application/json' -d '{\"order\":\"x-1\",\"account\":\"wp\"}' https://127.0.0.1:8443/api/adopt_order"
ok "the end" "●" g orders remove lab-1 --yes; ok "it is gone" '"state":"gone"' api show_order '{"order":"lab-1"}'

run() { local n=$1; shift; "$@" > /tmp/shop-$n 2>&1; local e=$?; while read -r l; do case $l in ok*) echo "ok   $n: ${l#ok   }";; BAD*) no "$n: ${l#BAD  } $(grep -v '^ok\|^BAD\|^link' /tmp/shop-$n | tail -3)";; esac; done < /tmp/shop-$n; [ $e = 0 ] || no "$n ended with $e: $(tail -2 /tmp/shop-$n)"; }
for m in php whmcs hostbill blesta wisecp fossbilling clientexec; do run $m $P $T/stand.php $m; done
command -v python3 >/dev/null && run python python3 $T/life.py
N=$(ls -d /opt/gockpit/node/*/bin/node /usr/bin/node 2>/dev/null | tail -1); [ -n "$N" ] && run node $N $T/life.mjs || echo "no Node.js here"
sleep 3; bad "nothing is left" sh -c 'gockpit accounts --en | grep shops.example'
for x in shsmall shbig; do g plans remove $x --yes >/dev/null; done
ok "description" '"openapi":"3.1.0"' curl -sk -H "Authorization: Bearer $APP" https://127.0.0.1:8443/api
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
