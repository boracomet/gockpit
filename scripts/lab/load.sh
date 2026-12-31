#!/bin/bash
# load.sh: what a server remembers about its load, when it warns, and the advice of the doctor about safety. SSH, the
# firewall and the password of root of this container are changed for a moment.
. "$(dirname "$0")/lib.sh"; L=/tmp/load.log; D=/etc/gockpit/state/load
one() { local n=$1; shift; "$@" >$L 2>&1 && echo "ok   $n" || no "$n: $(tail -c 300 $L)"; }
gone() { local n=$1 w=$2; shift 2; "$@" 2>&1 | grep -qF -- "$w" && no "$n: '$w' is still there" || echo "ok   $n"; }
ready
echo "- the history"
systemctl stop gockpit-engine; mkdir -p $D; cp -a $D /tmp/load.kept 2>/dev/null; G=$((1 << 30))
now=$(date +%s); all=$((100 * G)); : > $D/hour; : > $D/five
for i in $(seq 720 -1 1); do echo "$((now - i * 3600)),12.0,30.0,0.50,$((2 * G)),$((4 * G)),0,$((60 * G + (720 - i) * G / 24)),$all,1000,2000"; done >> $D/hour
for i in $(seq 280 -1 1); do echo "$((now - i * 300)),40.0,77.0,0.50,$((3 * G)),$((4 * G)),0,$((90 * G)),$all,1000,2000"; done >> $D/five
printf '1799999999,12' >> $D/five # the power went away in the middle of a line
systemctl start gockpit-engine; sleep 2
ok "thirty days" "full in about 1" g load; ok "one day" "77 %" g load --days 1; ok "nothing else" "12 % on average" g load --days 365
bad "more days than there are" g load --days 900
ok "the last day is back after a restart" 270 bash -c "gockpit api GET /servers/1 | tr -d ' \n' | grep -o '\"day\":\[.*\"services\"' | grep -o '\"at\"' | wc -l | sed 's/2[5-9][0-9]/270/'"
bad "the user of the panel reading it" runuser -u gockpit -- cat $D/hour
echo "  (five minutes, until the server writes a line of its own)"
late5() { for i in $(seq 66); do [ "$(tail -1 $D/five | tr ',' '\n' | wc -l)" = 11 ] && return; sleep 5; done; return 1; }
one "a line after the broken one" late5
echo "- when it warns"
one "levels" g load warn --disk 10 --memory off --cpu 85; ok "they are kept" "85 %" g load warn; ok "and off is off" never g load warn
systemctl restart gockpit; late "the administrators hear of the disk" "is nearly full" bash -c "gockpit api GET /settings --en | tr ',' '\n' | grep subject"
one "as before" g load warn --disk 90 --memory 95 --cpu off
echo "- advice"
K=/root/.ssh/authorized_keys; mkdir -p -m 700 /root/.ssh; cp -a $K /tmp/keys.kept 2>/dev/null; : > $K; hash=$(grep ^root: /etc/shadow | cut -d: -f2)
echo "root:Lab-$RANDOM-$RANDOM-Kelime" | chpasswd; echo "PermitRootLogin yes" > /etc/ssh/sshd_config.d/05-lab.conf; mkdir -p /run/sshd
ok "root comes in with a password" "root can sign in over SSH" g doctor; ok "without a key there is no button" "Give root an SSH key first" g doctor
g doctor --only advice:root >/dev/null 2>&1; ok "and nothing happens" "permitrootlogin yes" sshd -T -C user=root,host=x,addr=203.0.113.1
ssh-keygen -q -t ed25519 -N '' -f /tmp/labkey <<<y >/dev/null 2>&1; cat /tmp/labkey.pub >> $K
one "with a key it is closed" g doctor --only advice:root; ok "SSH says so itself" "permitrootlogin without-password" sshd -T -C user=root,host=x,addr=203.0.113.1; gone "the advice is gone" "root can sign in" g doctor
rm -f /etc/ssh/sshd_config.d/00-gockpit-root.conf; mv /etc/ssh/sshd_config.d/05-lab.conf /etc/ssh/sshd_config.d/00-a-lab.conf
bad "another line comes first" g doctor --only advice:root; [ -e /etc/ssh/sshd_config.d/00-gockpit-root.conf ] && no "a file without effect stays" || echo "ok   no file without effect stays"
one "put aside" g doctor aside root; ok "it stands at the end" "Put aside:" g doctor; one "back again" g doctor aside root --back
bad "something broken put aside" gockpit api POST /doctor/aside '{"id":"service:nginx"}'
rm -f /etc/ssh/sshd_config.d/00-a-lab.conf; usermod -p "$hash" root; if [ -e /tmp/keys.kept ]; then mv /tmp/keys.kept $K; else rm -f $K; fi; rm -f /tmp/labkey*
gone "a locked root needs no advice" "root can sign in" g doctor
g firewall on >/dev/null; g firewall confirm >/dev/null 2>&1; gone "with the firewall no port is open to all" "Everybody can reach port" g doctor
if command -v mariadbd >/dev/null; then
	python3 -V >/dev/null 2>&1 && { python3 -m http.server --bind 0.0.0.0 27017 >/dev/null 2>&1 & W=$!; sleep 1; gone "the firewall keeps MongoDB's port shut" "port 27017" g doctor; g firewall off >/dev/null; g firewall confirm >/dev/null 2>&1; ok "without it everybody gets there" "Everybody can reach port 27017" g doctor; ok "and the doctor says why" "The firewall is off" g doctor; kill $W; }
fi
touch /run/reboot-required; echo linux-image-lab > /run/reboot-required.pkgs; ok "a restart is due" "linux-image-lab" g doctor; rm -f /run/reboot-required*; gone "and done" "waits for a restart" g doctor
one "updates at night" g doctor --only advice:nights; ok "they are on" 'Unattended-Upgrade "1"' apt-config dump APT::Periodic::Unattended-Upgrade; gone "no advice about them any more" "wait for somebody to install" g doctor
systemctl stop gockpit-engine; rm -rf $D; [ -d /tmp/load.kept ] && mv /tmp/load.kept $D; systemctl start gockpit-engine
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
