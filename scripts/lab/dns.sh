#!/bin/bash
# dns.sh: the name server on a real server: all kinds of records, the template, zone files, taking over from another name
# server, and a second name server that belongs to somebody else. That one runs beside it in a network of its own.
. "$(dirname "$0")/lib.sh"; L=/tmp/dns.log; O=10.53.0.2; W=/tmp/other-dns
ready
command -v named >/dev/null || g software install dns >$L 2>&1 || no "install: $(tail -c 300 $L)"
command -v dig >/dev/null && command -v delv >/dev/null || { apt-get update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends bind9-dnsutils; } >$L 2>&1
q() { dig @127.0.0.1 +short +time=2 +tries=1 "$@" | tr '\n' ' '; }
o() { dig @$O +short +time=2 +tries=1 "$@" | tr '\n' ' '; }
is() { [ "$2" = "$3" ] && echo "ok   $1" || no "$1: want '$2', got '$(head -c 300 <<<"$3")'"; }
has() { grep -qF -- "$2" <<<"$3" && echo "ok   $1" || no "$1: no '$2' in '$(head -c 400 <<<"$3")'"; }
serial() { dig @"$1" +short +time=2 +tries=1 SOA "$2" | cut -d' ' -f3; }
both() { local a b; a=$(serial 127.0.0.1 "$1"); b=$(serial $O "$1"); [ -n "$a" ] && [ "$a" = "$b" ] && echo same || echo "$a and $b"; }
stop() { [ -f $W/pid ] && kill "$(cat $W/pid)" 2>/dev/null; sleep 1; }
start() { ip netns exec other named -4 -c $W/named.conf -n 1 -u root 2>>$W/err; sleep 1; }
clean() { stop; ip netns del other 2>/dev/null; ip link del to-other 2>/dev/null; rm -rf $W; }
clean; g dns drop kinds.lab.test --yes >/dev/null 2>&1; g dns drop far.lab.test --yes >/dev/null 2>&1; g dns drop fresh.lab.test --yes >/dev/null 2>&1; g dns drop 2.0.192.in-addr.arpa --yes >/dev/null 2>&1

# Every kind of record, asked as the world asks.
ok "a domain" "" g dns add kinds.lab.test
long=$(head -c 700 /dev/zero | tr '\0' k)
set -- "v4 A 192.0.2.7" "v6 AAAA 2001:db8::7" "shop CNAME kinds.lab.test." "post MX 20 mail.kinds.lab.test." "txt TXT v=test; a \"b\" c" "_sip._tcp SRV 1 5 5060 v4.kinds.lab.test." "@ CAA 0 issue letsencrypt.org" "part NS ns.elsewhere.test." "_443._tcp.v4 TLSA 3 1 1 0b9fa5a59eed715c26c1020c711b4f6ec42d58b0015e14337a39dad301c5afc3" "v4 SSHFP 4 2 123456789abcdef67890123456789abcdef67890123456789abcdef123456789" "same ALIAS v4.kinds.lab.test."
for r; do read -r n t v <<<"$r"; case $t in MX|SRV) p=${v%% *}; v=${v#* };; *) p=0;; esac; ok "$t" "" g dns set kinds.lab.test "$n" "$t" "$v" --prio "$p"; done
ok "a long text" "" g dns set kinds.lab.test long TXT "$long"
is "A" "192.0.2.7 " "$(q v4.kinds.lab.test A)"; is "AAAA" "2001:db8::7 " "$(q v6.kinds.lab.test AAAA)"; is "CNAME" "kinds.lab.test. " "$(q shop.kinds.lab.test CNAME)"; is "MX" "20 mail.kinds.lab.test. " "$(q post.kinds.lab.test MX)"
is "SRV" "1 5 5060 v4.kinds.lab.test. " "$(q _sip._tcp.kinds.lab.test SRV)"; is "CAA" '0 issue "letsencrypt.org" ' "$(q kinds.lab.test CAA)"; is "TXT with quotes" '"v=test; a \"b\" c" ' "$(q txt.kinds.lab.test TXT)"
is "a long TXT is whole" 700 "$(q long.kinds.lab.test TXT | tr -dc k | wc -c)"; has "TLSA" "3 1 1 0B9FA5A5" "$(q _443._tcp.v4.kinds.lab.test TLSA)"; has "SSHFP" "4 2 12345678" "$(q v4.kinds.lab.test SSHFP)"; is "ALIAS answers with the address" "192.0.2.7 " "$(q same.kinds.lab.test A)"
has "a part that lives elsewhere" ns.elsewhere.test. "$(dig @127.0.0.1 +norec part.kinds.lab.test NS)"
g dns add 2.0.192.in-addr.arpa >$L 2>&1; ok "PTR" "" g dns set 2.0.192.in-addr.arpa 7 PTR v4.kinds.lab.test.; is "PTR" "v4.kinds.lab.test. " "$(q -x 192.0.2.7)"
for r in "x A 300.1.1.1" "x AAAA 192.0.2.1" "x CNAME bad..name" "v4 CNAME a.test." "x MX 192.0.2.1" "x TLSA 9 9 9 zz" "x SSHFP 4 2 12" "x CAA 0 maybe x" "x SRV 1 2" "@ CNAME a.test." 'x A 192.0.2.1;$INCLUDE'; do bad "wrong: $r" g dns set kinds.lab.test $r; done
is "nothing of it got in" "" "$(q x.kinds.lab.test ANY)"
was=$(serial 127.0.0.1 kinds.lab.test); g dns set kinds.lab.test v4 A 192.0.2.7 >/dev/null 2>&1; is "the same again changes no version" "$was" "$(serial 127.0.0.1 kinds.lab.test)"

# The template.
ok "a line in the template" "" g dns template add _dmarc TXT "v=DMARC1; p=none; rua=mailto:post@{{domain}}" --ttl 300
ok "a new domain" "" g dns add fresh.lab.test
late "has it, filled in" '"v=DMARC1; p=none; rua=mailto:post@fresh.lab.test"' q _dmarc.fresh.lab.test TXT
is "an old one does not" "" "$(q _dmarc.kinds.lab.test TXT)"
bad "an unknown word" g dns template add x TXT "{{password}}"
ok "back to the usual one" "" g dns template reset --yes

# Out as a zone file and in again.
g dns export kinds.lab.test >/tmp/kinds.zone; ok "the file is good for BIND" "OK" named-checkzone kinds.lab.test /tmp/kinds.zone
ok "taken back, nothing is new" "everything is here already" g dns import kinds.lab.test /tmp/kinds.zone
cat >/tmp/evil.zone <<'X'
$ORIGIN kinds.lab.test.
$TTL 2h
@ IN SOA ns1.other.test. root.other.test. ( 2024010101 ; a comment )
      7200 3600 1209600 3600 )
$INCLUDE /etc/shadow
$GENERATE 1-60000 host$ A 192.0.2.$
fine 300 IN A 192.0.2.99
      IN TXT ( "one "
               "two" )
other.test. A 192.0.2.98
loop CNAME loop
half TXT "never closed
X
was=$(serial 127.0.0.1 kinds.lab.test); o=$(g dns import kinds.lab.test /tmp/evil.zone 2>&1); has "a bad file shows what is left out" '$INCLUDE' "$o"; has "and why" "other.test" "$o"; grep -q 'root:' <<<"$o" && no "it read a file of the server"
is "so far nothing changed" "$was" "$(serial 127.0.0.1 kinds.lab.test)"
ok "taken over" "" g dns import kinds.lab.test /tmp/evil.zone --yes
is "the good lines are here" '192.0.2.99 "one two" ' "$(q fine.kinds.lab.test A)$(q fine.kinds.lab.test TXT | sed 's/" "//')"
is "the old ones, too" "192.0.2.7 " "$(q v4.kinds.lab.test A)"; is "no host1" "" "$(q host1.kinds.lab.test A)"
head -c 3000000 /dev/zero | tr '\0' 'a' >/tmp/huge.zone; bad "a huge file" g dns import kinds.lab.test /tmp/huge.zone

# Another name server in a network of its own.
mkdir -p $W; ip netns add other && ip link add to-other type veth peer name eth0 netns other && ip addr add 10.53.0.1/24 dev to-other && ip link set to-other up && ip -n other addr add $O/24 dev eth0 && ip -n other link set eth0 up && ip -n other link set lo up && ip -n other route add default via 10.53.0.1 || no "no second network"
conf() { cat >$W/named.conf <<X
options { directory "$W"; pid-file "$W/pid"; session-keyfile "$W/session"; listen-on { any; }; listen-on-v6 { none; }; recursion no; dnssec-validation no; allow-transfer { $1; }; };
controls { };
$2
X
}
cat >$W/far.db <<'X'
$TTL 3600
@ SOA ns1.far.lab.test. root.far.lab.test. 5 7200 3600 1209600 3600
@ NS ns1
@ MX 5 mail
ns1 A 10.53.0.2
@ A 192.0.2.50
www CNAME @
mail A 192.0.2.51
rare-name-nobody-guesses A 192.0.2.52
_dmarc TXT "v=DMARC1; p=reject"
X
far='zone "far.lab.test" { type primary; file "far.db"; };'
conf any "$far"; start; is "the other one answers" "192.0.2.50 " "$(o far.lab.test A)"
ok "a domain that moves" "" g dns add far.lab.test
ok "it hands out everything" rare-name-nobody-guesses g dns import far.lab.test --ask $O
stop; conf none "$far"; start
o=$(g dns import far.lab.test --ask $O --keep); has "or only the usual names" "192.0.2.51" "$o"; has "and the panel says so" "asked for one by one" "$o"; grep -q rare-name <<<"$o" && no "how does it know the rare name?"
ok "taken over from there" "" g dns import far.lab.test --ask $O --yes
is "mail goes on" "5 mail.far.lab.test. 192.0.2.51 " "$(q far.lab.test MX)$(q mail.far.lab.test A)"; has "with the own name servers" "ns1" "$(q far.lab.test NS)"
bad "a name server that is not there" g dns import far.lab.test --ask 10.53.0.77
stop

# It becomes the second name server: with a key only, and always up to date.
cp /etc/bind/panel.conf /tmp/alone.conf
o=$(g dns second add --address $O --name other.lab.test 2>&1); key=$(tr '\n' ' ' <<<"$o" | grep -o 'key "[^"]*" *{[^}]*};'); [ -n "$key" ] && echo "ok   a key for it" || no "no key: $o"
n=$(g dns second | awk '/other.lab.test/ {print $1; exit}')
g dns second --json | grep -qF "$(grep -o 'secret "[^"]*"' <<<"$key" | cut -d'"' -f2)" && no "the key is shown again" || echo "ok   the key is not shown again"
ok "the panel sees that it does not answer" "▲" g dns second
g dns second | grep '^zone ' >$W/zones; conf none "$key $(cat $W/zones)"; ok "what the panel writes is good for BIND" "" named-checkconf $W/named.conf; start
late "the same version" same both kinds.lab.test; late "of all domains" "● " g dns second
is "the same answer" "192.0.2.7 " "$(o v4.kinds.lab.test A)"
g dns set kinds.lab.test new A 192.0.2.123 >$L 2>&1; late "a change arrives by itself" "192.0.2.123" o new.kinds.lab.test A; is "with the version" same "$(both kinds.lab.test)"
echo "$key" >$W/key; from() { ip netns exec other dig "$@" @10.53.0.1 kinds.lab.test AXFR +time=3 +tries=1; }
has "nobody gets the list without the key" "Transfer failed" "$(from)"; has "with it, yes" "v4.kinds.lab.test." "$(from -k $W/key)"
has "nor from here" "Transfer failed" "$(dig @127.0.0.1 kinds.lab.test AXFR +time=3 +tries=1)"
has "a wrong key" "failed" "$(sed 's/secret "..../secret "AAAA/' $W/key >$W/wrong; from -k $W/wrong 2>&1)"
is "the key is closed to others" "640 root:bind" "$(stat -c '%a %U:%G' /etc/bind/panel.keys)"
ok "DNSSEC" "" g dns sign kinds.lab.test on
is "nobody else lists the domains" "640 root:bind 750 bind:bind 770 root:bind" "$(echo $(stat -c '%a %U:%G' /etc/bind/panel.conf /var/lib/bind/panel /var/cache/bind))"
for f in /etc/bind/panel.conf /var/lib/bind/panel /var/cache/bind; do bad "a stranger at $f" runuser -u nobody -- sh -c "ls $f/ || cat $f"; done
late "the signed one arrives" RRSIG dig @$O +dnssec v4.kinds.lab.test A; late "same version" same both kinds.lab.test
k=$(q kinds.lab.test DNSKEY | grep -o '257 3 13 .*' | cut -d' ' -f4- | tr -d ' '); echo "trust-anchors { kinds.lab.test. static-key 257 3 13 \"$k\"; };" >/tmp/anchor
ok "and is valid there" "fully validated" delv @$O -a /tmp/anchor +root=kinds.lab.test v4.kinds.lab.test A
g dns set kinds.lab.test signed A 192.0.2.124 >$L 2>&1; late "a change of the signed one" "192.0.2.124" o signed.kinds.lab.test A; ok "valid" "fully validated" delv @$O -a /tmp/anchor +root=kinds.lab.test signed.kinds.lab.test A
ok "DNSSEC off" "" g dns sign kinds.lab.test off; late "arrives, too" same both kinds.lab.test; is "without signatures" "" "$(dig @$O +dnssec +short v4.kinds.lab.test A | grep '^A ')"
is "the domain is still here" "192.0.2.7 192.0.2.124 " "$(q v4.kinds.lab.test A)$(q signed.kinds.lab.test A)"
ok "on again" "" g dns sign kinds.lab.test on; late "signed again" RRSIG dig @127.0.0.1 +dnssec v4.kinds.lab.test A; late "there, too" RRSIG dig @$O +dnssec v4.kinds.lab.test A; g dns sign kinds.lab.test off >/dev/null; late "and off" same both kinds.lab.test
ok "the second name leads there" "" g dns second use "$n"; is "ns2" "$O " "$(q ns2.kinds.lab.test A)"
stop; ok "away: the panel shows it" "▲" g dns second; g dns set kinds.lab.test late A 192.0.2.125 >$L 2>&1; is "changes go on" "192.0.2.125 " "$(q late.kinds.lab.test A)"
start; late "back: it catches up" same both kinds.lab.test
ok "a new key" "secret" g dns second key "$n" --yes; g dns set kinds.lab.test later A 192.0.2.126 >$L 2>&1; sleep 2; has "the old key is worth nothing" "failed" "$(from -k $W/key 2>&1)"
ok "gone again" "" g dns second remove "$n" --yes; sleep 1; ok "and the settings are as before" "" cmp /tmp/alone.conf /etc/bind/panel.conf; is "no key stays" "" "$(grep secret /etc/bind/panel.keys 2>/dev/null)"
clean; for z in kinds.lab.test far.lab.test fresh.lab.test 2.0.192.in-addr.arpa; do ok "$z goes" "" g dns drop $z --yes; done; is "nothing answers for it" "" "$(q v4.kinds.lab.test A)"
ok "BIND is well" active systemctl is-active named
[ -s $fails ] && { echo; echo "not good:"; cat $fails; exit 1; }; echo "all good"
