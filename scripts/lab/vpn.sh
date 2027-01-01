#!/bin/bash
# vpn.sh: the panel behind a VPN, with devices and strangers that live in network namespaces of this server.
. "$(dirname "$0")/lib.sh"; L=/tmp/vpn.log
is() { [ "$2" = "$3" ] && echo "ok   $1" || no "$1: want '$2', got '$(head -c 300 <<<"$3")'"; }
one() { local n=$1; shift; "$@" >$L 2>&1 && echo "ok   $n" || no "$n: $(tail -c 300 $L)"; }
ready
if ! ip link add gkprobe type wireguard 2>/dev/null; then echo "this kernel has no WireGuard, nothing was tried"; g vpn make 2>&1 | tail -1; exit 1; fi; ip link del gkprobe
g accounts | grep -q ali@lab.test || g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null
g sites | grep -q acik.vpn.test || g sites add acik.vpn.test --static --user ali@lab.test >$L 2>&1 || no "a site: $(tail -c 300 $L)" # with it comes the Linux user
g vpn off >/dev/null 2>&1; g vpn own --forget >/dev/null 2>&1; g vpn drop --yes >/dev/null 2>&1
ip netns del world 2>/dev/null; ip link del w0 2>/dev/null # gate.sh uses the same addresses
# Three machines: a stranger, and two devices. Each has a cable of its own to this server.
for n in out:203.0.113 dev:198.51.100 two:192.0.2; do
	h=${n%%:*}; a=${n#*:}; ip netns del $h 2>/dev/null; ip link del v$h 2>/dev/null
	ip netns add $h; ip link add v$h type veth peer name eth0 netns $h; ip addr add $a.1/24 dev v$h; ip link set v$h up
	ip -n $h link set lo up; ip -n $h addr add $a.2/24 dev eth0; ip -n $h link set eth0 up; ip -n $h route add default via $a.1
done
me=203.0.113.1; port=8443; T=$((port+2)) # phpMyAdmin and Adminer answer at the second one
on() { local h=$1; shift; ip netns exec $h curl -sk -m 5 "$@"; } # on MACHINE curl…
st() { on "$@" -o /dev/null -w '%{http_code}'; }
pass() { g ai add "$@" --json | grep -o 'gp_[A-Za-z0-9]*' | head -1; }
A="Authorization: Bearer $(pass VPN-Yonetici --change)"; C="Authorization: Bearer $(pass VPN-Ali --as ali@lab.test)"
word=$(g password admin@lab.test | sed -n 2p | tr -d ' '); [ -n "$word" ] || no "no password for the administrator"
enter() { rm -f /tmp/jar.$1; ip netns exec $1 curl -sk -m 10 -c /tmp/jar.$1 -o /dev/null -w '%{http_code}' -H 'Accept: application/json' --data-urlencode email=admin@lab.test --data-urlencode "password=$word" "https://$2:$port/login"; }
order() { local h=$1 to=$2 p=$3; shift 3; ip netns exec $h curl -sk -m 15 -b /tmp/jar.$h -H 'Accept: application/json' -H 'Accept-Language: en' -H 'Content-Type: application/json' -d "${1:-{\}}" "https://$to:$port$p"; }

is "open: the administrator comes from anywhere" 200 "$(st out -H "$A" https://$me:$port/servers)"
one "make the network" g vpn make; ok "it runs" active g vpn; ok "it starts with the server" enabled systemctl is-enabled gockpit-vpn
IN=$(g vpn --json | grep -o '"here": "[0-9.]*' | cut -d'"' -f4); U=$(g vpn --json | grep -o '"port": [0-9]*' | grep -o '[0-9]*')
[ -n "$IN" ] && echo "ok   the panel has the address $IN, UDP $U" || { no "no address"; exit 1; }
is "only root reads the key" "600 root" "$(stat -c '%a %U' /etc/gockpit/vpn/key)"; is "and the folder" "700 root" "$(stat -c '%a %U' /etc/gockpit/vpn)"
bad "closing before anybody came through" gockpit vpn on --en
conf() { g vpn add "$1" --for linux --at "$2" | sed -n '/^\[Interface\]/,/^PersistentKeepalive/p'; }
mkdir -p /tmp/vpn; conf Telefon 198.51.100.1 > /tmp/vpn/wgtel.conf; conf Laptop 192.0.2.1 > /tmp/vpn/wglap.conf; chmod 600 /tmp/vpn/*
bad "the same name twice" gockpit vpn add Telefon --en
one "the first device connects" ip netns exec dev wg-quick up /tmp/vpn/wgtel.conf; one "the second one" ip netns exec two wg-quick up /tmp/vpn/wglap.conf
is "through the VPN: the panel answers" 200 "$(st dev -H "$A" https://$IN:$port/vpn)"; ok "and knows it" '"inside":true' on dev -H "$A" https://$IN:$port/vpn
ok "a stranger is outside" '"inside":false' on out -H "$A" -H "X-Forwarded-For: ${IN%.*}.2" https://$me:$port/vpn
ok "the list shows when it was here" "last seen" g vpn --en
# A device gets to the panel and nowhere else.
for p in 22 80 443 3306 8444; do ip netns exec dev timeout 3 bash -c "exec 3<>/dev/tcp/$IN/$p" 2>/dev/null && no "a device reaches port $p" || echo "ok   a device does not reach port $p"; done
sed -i 's#^AllowedIPs.*#AllowedIPs = 0.0.0.0/0#; /^PersistentKeepalive/a Table = off' /tmp/vpn/wgtel.conf; sed -i '/^Table/d; s/^Address/Table = off\nAddress/' /tmp/vpn/wgtel.conf
ip netns exec dev wg-quick down /tmp/vpn/wgtel.conf >/dev/null 2>&1; one "a device that wants everything" ip netns exec dev wg-quick up /tmp/vpn/wgtel.conf
ip -n dev route add ${IN%.*}.0/24 dev wgtel 2>/dev/null; ip -n dev route add 203.0.113.0/24 dev wgtel; sysctl -qw net.ipv4.ip_forward=1
ip netns exec dev ping -c1 -W2 ${IN%.*}.3 >/dev/null 2>&1 && no "a device reaches another one" || echo "ok   a device does not reach another one"
ip netns exec dev ping -c1 -W2 203.0.113.2 >/dev/null 2>&1 && no "a device goes on into the internet" || echo "ok   a device does not go on into the internet"
is "but still the panel" 200 "$(st dev -H "$A" https://$IN:$port/vpn)"
runuser -u ali -- curl -sk -m 3 https://${IN%.*}.2:80 >/dev/null 2>&1; runuser -u ali -- timeout 3 bash -c "exec 3<>/dev/tcp/${IN%.*}.2/22" 2>/dev/null && no "a customer reaches a device" || echo "ok   a customer's program does not reach a device"
is "a device reaches the tools for databases" 410 "$(st dev https://$IN:$T/)"; is "while it is open, a stranger too" 410 "$(st out https://$me:$T/)"
# Somebody who only looks like a device.
ip -n out addr add ${IN%.*}.2/32 dev eth0; ip -n out route add $IN/32 via $me
is "a borrowed address gets no answer" 000 "$(st out --interface ${IN%.*}.2 https://$me:$port/login)"; is "the inner address does not answer outside" 000 "$(st out https://$IN:$port/login)"
is "nor at the tools" "000 000" "$(st out --interface ${IN%.*}.2 https://$me:$T/) $(st out https://$IN:$T/)"

echo "- the trial"
bad "an app password closing the door" bash -c "ip netns exec dev curl -sk -m 10 -H '$A' -H 'Content-Type: application/json' -d '{\"door\":\"admins\"}' -f https://$IN:$port/vpn/close"
is "sign in over the VPN" 200 "$(enter dev $IN)"; is "sign in outside" 200 "$(enter out $me)"
TTY=/root/lab/tty-browser; term() { local h=$1 to=$2; shift 2; COOKIE=$(awk 'NF == 7 { print $6 "=" $7 }' /tmp/jar.$h) PASSWORD=$word AT=$to:$port ip netns exec $h $TTY "$@"; } # a terminal in the browser of MACHINE at ADDRESS
ok "a terminal as root over the VPN" "uid=0" term dev $IN root 1 'want:#' 'type:id\r' want:uid=0
ORIGIN=https://$IN bad "from a page at another port" term dev $IN root 1 'want:#'
term out $me root 1 'want:#' over:VPN sleep:0 >/tmp/term.out 2>&1 & far=$!
sleep 2
ok "closing from outside is refused" "from outside" order out $me /vpn/close '{"door":"admins"}'
ok "closing from the VPN" '"ok":true' order dev $IN /vpn/close '{"door":"admins"}'; is "the outside is closed" 403 "$(st out -H "$A" https://$me:$port/servers)"
wait $far && echo "ok   an open terminal outside ends" || no "a terminal outside goes on: $(tail -c 300 /tmp/term.out)"
bad "a new one outside" term out $me open /servers/1/terminal/open sleep:1; ok "inside it opens" "uid=0" term dev $IN root 1 'want:#' 'type:id\r' want:uid=0
ok "keeping it from outside is refused" '"vpn"' order out $me /vpn/keep
sleep 62; is "after a minute it is open again" 200 "$(st out -H "$A" https://$me:$port/servers)"; ok "and says so" "open from everywhere" g vpn
echo "- tools for databases"
for p in mariadb adminer; do g software | grep -w "$p" | grep -q "●" || one "$p" g software install $p; done; one "Adminer opens" g databases tool mariadb adminer
g databases | grep -q ali_kapi || one "a database" g databases add kapi --site acik.vpn.test
D=$(g databases --json | tr -d ' \n' | grep -o '"id":[0-9]*,[^{}]*"name":"ali_kapi"' | tail -1 | grep -o '[0-9]*' | head -1); [ -n "$D" ] || no "the number of the database is not found"
ticket() { order "$1" "$2" "/databases/$D/open" | grep -o '"url":"https://[^"]*' | head -1 | cut -d'"' -f4; }
walk() { ip netns exec "$1" curl -skL -m 30 -b /tmp/jar.$1 -c /tmp/jar.$1.tool -o /tmp/tool.$1 -w '%{http_code}' "$2"; } # goes in with the session of that machine
K=$(ticket dev $IN); [ "${K%/enter/*}" = "https://$IN:$T" ] && echo "ok   the way to a tool stays in the VPN" || no "a visit over the VPN leads to '${K%/enter/*}'"
is "a tool opens over the VPN" 200 "$(walk dev "$K")"; grep -qi adminer /tmp/tool.dev && echo "ok   it is Adminer" || no "not Adminer: $(head -c 200 /tmp/tool.dev)"
echo "- only administrators"
ok "closed again" '"ok":true' order dev $IN /vpn/close '{"door":"admins"}'; ok "kept" '"ok":true' order dev $IN /vpn/keep
shut() {
	is "$1: administrator outside" 403 "$(st out -H "$A" https://$me:$port/servers)"; late "$1: over the VPN" 200 st dev -H "$A" https://$IN:$port/servers # a device notices after 15 seconds that the other end is new
	is "$1: a customer goes on" 200 "$(st out -H "$C" https://$me:$port/sites)"
}
is "the tools for an administrator outside" 410 "$(walk out "$(ticket dev $IN | sed "s#//$IN#//$me#")")"; is "and inside" 200 "$(walk dev "$(ticket dev $IN)")"
shut closed; is "the session from before" 403 "$(st out -b /tmp/jar.out https://$me:$port/)"; is "the right password outside" 401 "$(enter out $me)"
is "AI program outside" 403 "$(st out -H "$A" -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' https://$me:$port/mcp)"
is "a customer's program with the administrator's password" 403 "$(runuser -u ali -- curl -sk -m 5 -o /dev/null -w '%{http_code}' -H "$A" https://127.0.0.1:$port/servers)"
is "also at the inner address" 403 "$(runuser -u ali -- curl -sk -m 5 -o /dev/null -w '%{http_code}' -H "$A" https://$IN:$port/servers)"
is "root on this computer" 200 "$(curl -sk -m 5 -o /dev/null -w '%{http_code}' -H "$A" https://127.0.0.1:$port/servers)"; ok "the command line" panel.lab g servers
ok "the device in use stays" "exactly this" order dev $IN /vpn/devices/remove '{"name":"Telefon"}'
systemctl restart gockpit-engine; sleep 3; shut "engine restarted"; systemctl restart gockpit; sleep 4; shut "panel restarted"; one "VPN restarted" systemctl restart gockpit-vpn; sleep 1; shut "VPN restarted"
bad "stopping the VPN while closed" gockpit api POST /servers/1/services/gockpit-vpn/stop '{}' --en
one "firewall off" g firewall off; g firewall confirm >/dev/null 2>&1; shut "firewall off"; one "firewall on" g firewall on; one "kept" g firewall confirm; shut "firewall on"
ok "UDP is open in the firewall" "udp dport" bash -c "nft list table inet panel | grep 'udp dport' | grep $U"
cp /usr/local/bin/gockpit /tmp/new; ok "update" "kept running" gockpit update /tmp/new --en; sleep 2; shut "updated"
echo "- everybody"
ok "everybody needs it" '"ok":true' order dev $IN /vpn/close '{"door":"all"}'; ok "kept" '"ok":true' order dev $IN /vpn/keep
is "the port is silent outside" 000 "$(st out https://$me:$port/login)"; is "over the VPN it answers" 200 "$(st dev https://$IN:$port/login)"; is "the customer needs it, too" 200 "$(st dev -H "$C" https://$IN:$port/sites)"
is "a customer's program on this server" 403 "$(runuser -u ali -- curl -sk -m 5 -o /dev/null -w '%{http_code}' https://127.0.0.1:$port/login)"; ok "the command line" panel.lab g servers
is "the port of the tools is silent outside" 000 "$(st out https://$me:$T/)"; is "over the VPN they open" 200 "$(walk dev "$(ticket dev $IN)")"; is "a customer's program does not get to them" 403 "$(runuser -u ali -- curl -sk -m 5 -o /dev/null -w '%{http_code}' https://127.0.0.1:$T/)"
is "the rules name the two ports of the panel and no other" "dport $port dport $T" "$(nft list table inet panel_vpn | grep -o 'dport [0-9]*' | sort -u | xargs)"; is "websites stay open" 200 "$(on out -o /dev/null -w '%{http_code}' --resolve acik.vpn.test:443:$me https://acik.vpn.test/)"
g sites | grep -q git.lab.test || g sites add git.lab.test --static >/dev/null 2>&1; g sites set git.lab.test --git https://git.example/a/b.git >$L 2>&1; systemctl restart gockpit; sleep 3
late "a site with Git opens a slit" 403 st out https://$me:$port/login; is "its service gets an answer" 404 "$(st out -X POST -d '{}' https://$me:$port/hook/wrong-secret)"; is "nothing else does" 403 "$(st out -H "$A" https://$me:$port/servers)"
is "the slit does not open the tools" 000 "$(st out https://$me:$T/)"
g sites remove git.lab.test --yes --files >/dev/null; systemctl restart gockpit; sleep 3; late "without it the slit closes" 000 st out https://$me:$port/login
echo "- trouble"
cp /etc/gockpit/vpn/wg.conf /tmp/wg.conf; echo nonsense > /etc/gockpit/vpn/wg.conf; systemctl restart gockpit-vpn 2>/dev/null; ok "a VPN that does not start is shown" "failed" g vpn
systemctl restart gockpit; late "and the administrators get a letter" "VPN for the panel" bash -c "gockpit api GET /settings --en | tr ',' '\n' | grep subject"
systemctl stop gockpit; ok "the emergency way without the panel" "from everywhere" g vpn off; systemctl start gockpit; sleep 3; is "it is open" 200 "$(st out -H "$A" https://$me:$port/servers)"
cp /tmp/wg.conf /etc/gockpit/vpn/wg.conf; one "the VPN again" systemctl restart gockpit-vpn; late "devices are back" 200 st dev -H "$A" https://$IN:$port/vpn
one "a device goes" g vpn remove Telefon; is "its key opens nothing" 000 "$(st dev https://$IN:$port/login)"; late "the other one stays" 200 st two https://$IN:$port/login
K=$(sed -n 's/^PrivateKey = //p' /tmp/vpn/wglap.conf); { grep -rqF "$K" /var/lib/gockpit /etc/gockpit; } && no "the key of a device was kept" || echo "ok   the key of a device is nowhere on the server"
journalctl --no-pager -q | grep -qF "$K" && no "the key is in the log" || echo "ok   and not in the log"
one "the network goes" g vpn drop --yes; is "with its rules" "" "$(nft list table inet panel_vpn 2>/dev/null | grep chain)"; is "and its key" "" "$(ls /etc/gockpit/vpn/key 2>/dev/null)"; [ -e /sys/class/net/gockpit-vpn ] && no "the interface is still there" || echo "ok   and its interface"

echo "- a VPN that was there before"
g firewall off >/dev/null; g firewall confirm >/dev/null 2>&1 # its port is not in our list
ip link del wgco 2>/dev/null; umask 077; wg genkey > /tmp/k1; wg genkey > /tmp/k2; ip link add wgco type wireguard; wg set wgco listen-port 51999 private-key /tmp/k1 peer "$(wg pubkey < /tmp/k2)" allowed-ips 10.200.0.2/32; ip addr add 10.200.0.1/24 dev wgco; ip link set wgco up
ip -n two link add wgco type wireguard; ip netns exec two wg set wgco private-key /tmp/k2 peer "$(wg pubkey < /tmp/k1)" allowed-ips 10.200.0.0/24 endpoint 192.0.2.1:51999; ip -n two addr add 10.200.0.2/24 dev wgco; ip -n two link set wgco up
ok "it is in the list" wgco g vpn own; bad "the whole internet" gockpit vpn own 0.0.0.0/0 --en; one "choose it" g vpn own --through wgco; ok "with its addresses" 10.200.0.0/24 g vpn
ok "somebody in it is inside" '"inside":true' on two -H "$A" https://10.200.0.1:$port/vpn; ip -n out addr add 10.200.0.9/32 dev eth0
is "sign in there" 200 "$(enter two 10.200.0.1)"; ok "close" '"ok":true' order two 10.200.0.1 /vpn/close '{"door":"all"}'; ok "keep" '"ok":true' order two 10.200.0.1 /vpn/keep
is "outside is closed" 000 "$(st out https://$me:$port/login)"; is "in the VPN it is open" 200 "$(st two https://10.200.0.1:$port/login)"; is "a borrowed address from it" 000 "$(st out --interface 10.200.0.9 https://$me:$port/login)"
is "the tools: outside, in it, borrowed" "000 410 000" "$(st out https://$me:$T/) $(st two https://10.200.0.1:$T/) $(st out --interface 10.200.0.9 https://$me:$T/)"
bad "forgetting the only way" gockpit vpn own --forget --en; one "off" g vpn off; one "forget it" g vpn own --forget; is "open" 200 "$(st out https://$me:$port/login)"
ip link del wgco; for h in out dev two; do ip netns del $h; done; rm -rf /tmp/vpn /tmp/k1 /tmp/k2 /tmp/jar.*
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
