#!/bin/bash
# whmcs.sh: the module for WHMCS against the real panel, with a stand-in for WHMCS itself. And the API it uses.
. "$(dirname "$0")/lib.sh"; HERE=$(cd "$(dirname "$0")" && pwd); M=$HERE/whmcs/modules/servers/gockpit/gockpit.php
ready; P=$(ls /usr/bin/php[0-9]* 2>/dev/null | grep -E '[0-9]$' | tail -1); [ -n "$P" ] || { no "there is no PHP"; exit 1; }
export APP=$(gockpit api POST /ai '{"program":"other","name":"WHMCS","may":"change"}' | grep -o 'gp_[A-Za-z0-9]*' | head -1)
export PIN=$(openssl s_client -connect 127.0.0.1:8443 </dev/null 2>/dev/null | openssl x509 -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | base64 | sed 's/^/sha256\/\//')
w() { $P $HERE/whmcs.php $M "$@" 2>&1; }
g accounts | grep -q shop@lab.test && g accounts remove shop@lab.test --yes >/dev/null
ok "test the connection" '"success":true' w TestConnection
ok "a strange certificate" '"success":false' env PIN= $P $HERE/whmcs.php $M TestConnection
ok "a wrong fingerprint" '"success":false' env PIN=sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA= $P $HERE/whmcs.php $M TestConnection
ok "a wrong password" '"success":false' env APP=gp_no $P $HERE/whmcs.php $M TestConnection
ok "a package nobody has" "There is no" w CreateAccount '{"configoption1":"Gold"}'
ok "an order" success w CreateAccount; ok "the account is there" shop@lab.test g accounts; late "with its website" 200 code shop.lab.test /
ok "a second order of the same client" success w CreateAccount '{"username":"Shop-2","domain":"","configoption3":""}'; ok "has an address of its own" shop+shop2@lab.test g accounts
ok "an unpaid invoice" success w SuspendAccount; late "the website is paused" 503 code shop.lab.test /
ok "it is paid" success w UnsuspendAccount; late "the website is back" 200 code shop.lab.test /
g plans add whbig --disk 2G --ram 512M --domains 9 >/dev/null; ok "a larger package" success w ChangePackage '{"configoption1":"whbig"}'; ok "it holds" '"disk":2048' sh -c 'gockpit api GET /customers | grep -o "\"shop@lab.test\".\{260\}"'
ok "a new password" success w ChangePassword '{"password":"Yeni-Fincan-92"}'; ok "a weak one says why" "" sh -c "! $P $HERE/whmcs.php $M ChangePassword '{\"password\":\"12345678\"}' | grep -q success"
to=$(w ServiceSingleSignOn | $P -r 'echo json_decode(fgets(STDIN), true)["redirectTo"] ?? "";'); ok "one click from the shop" "/login/link?word=" echo "$to"; here="https://127.0.0.1:8443/login/link?${to#*\?}"; jar=$(mktemp)
ok "it opens the panel" "303 https://127.0.0.1:8443/" curl -sk -c $jar -o /dev/null -w '%{http_code} %{redirect_url}' "$here"; ok "as the client" shop@lab.test curl -sk -b $jar -H 'Accept: application/json' https://127.0.0.1:8443/account; ok "and only once" 401 curl -sk -o /dev/null -w '%{http_code}' "$here"; rm -f $jar
ok "usage" '"7":{"diskusage":' w UsageUpdate; ok "the limit" '"disklimit":2048' w UsageUpdate
for u in shop1 Shop-2; do ok "the end of $u" success w TerminateAccount "{\"username\":\"$u\"}"; done; sleep 2; bad "nothing is left" sh -c 'gockpit accounts --en | grep shop'
g plans remove whbig --yes >/dev/null
ok "description" '"openapi":"3.1.0"' curl -sk -H "Authorization: Bearer $APP" https://127.0.0.1:8443/api
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
