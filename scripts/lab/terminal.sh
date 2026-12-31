#!/bin/bash
# terminal.sh: a customer types in a terminal in the browser on a real server: programs that draw the whole screen,
# the limits, the switch for one person, root, and that nothing stays behind.
. "$(dirname "$0")/lib.sh"; L=/tmp/terminal.log
T=/root/lab/tty-browser
ready
command -v vim >/dev/null && command -v htop >/dev/null && command -v less >/dev/null || { apt-get update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends vim htop less tmux; } >$L 2>&1
if ! g sites | grep -q php.lab.test; then g accounts add ali@lab.test --role customer --name Ali --account ali >/dev/null; g sites add php.lab.test --php 8.3 --user ali@lab.test >$L 2>&1 || no "a site: $(tail -c 300 $L)"; fi
if ! g sites | grep -q veli.lab.test; then g accounts add veli@lab.test --role customer --name Veli --account veli >/dev/null; g sites add veli.lab.test --static --user veli@lab.test >$L 2>&1 || no "another site: $(tail -c 300 $L)"; fi
is() { [ "$2" = "$3" ] && echo "ok   $1" || no "$1: want '$2', got '$(head -c 300 <<<"$3")'"; }
word() { g password "$1" | grep -oE '[A-Za-z0-9]+-[A-Za-z0-9]+-[A-Za-z0-9]+' | head -1; }
enter() { PASSWORD=$2 $T login "$1"; }
units() { systemctl list-units --all --no-legend 'gockpit-term-*' | wc -l; }
none() { late "$1" 0 units; }
site=$(g sites --json | tr -d '\n ' | grep -o '"id":[0-9]*[^{}]*"domain":"php.lab.test"' | grep -o '^"id":[0-9]*' | cut -d: -f2); [ -n "$site" ] || site=$(g api GET /sites | grep -o '"id":[0-9]*,[^{]*"domain":"php.lab.test"' | grep -o '[0-9]*' | head -1)
A=$(word ali@lab.test); C=$(enter ali@lab.test "$A"); export COOKIE=$C
[ -n "$C" ] && [ -n "$site" ] || no "cannot sign in ($site)"
g accounts terminal ali@lab.test off >/dev/null 2>&1
bad "without the right" $T open /sites/$site/terminal/open sleep:1
g accounts terminal ali@lab.test on >$L 2>&1 || no "switch on: $(cat $L)"
ok "SSH has a shell again" /bin/bash getent passwd ali

ok "a prompt in the folder of the site" php.lab.test $T open /sites/$site/terminal/open 'want:$' 'type:id -un; pwd; php -r "echo PHP_VERSION;"\r' 'want:8.3.' 'sleep:0.5'
o=$($T open /terminal/open 'want:$' 'type:pwd; id; stty size; echo $TERM\r' want:xterm sleep:0.5 2>&1); for w in /home/ali 'uid=' '(ali)' '24 80' xterm-256color; do grep -qF -- "$w" <<<"$o" && echo "ok   the whole account: $w" || no "the account: no $w in $o"; done
ok "another size" "31 101" $T open /terminal/open 'want:$' size:101x31 'type:stty size\r' 'want:31 101'
ok "the program hears of it" "TURNED 40 120" $T open /terminal/open 'want:$' 'type:turned() { echo TURN""ED $(stty size); }; trap turned WINCH; while :; do sleep 0.2; done\r' sleep:1 size:120x40 'want:TURNED 40 120'
ok "vim writes a file" "" $T open /sites/$site/terminal/open 'want:$' 'type:vim -u NONE deneme.txt\r' 'want:deneme.txt' size:100x40 'type:iMerhaba dünya ğüşiöç\x1b' sleep:0.5 'type::wq\r' 'want:$'
ok "and it is there" "Merhaba dünya ğüşiöç" cat /home/ali/sites/php.lab.test/deneme.txt
is "and belongs to the customer" ali "$(stat -c %U /home/ali/sites/php.lab.test/deneme.txt 2>&1)"
ok "less shows, turns pages and ends" "" $T open /terminal/open 'want:$' 'type:seq 1 5000 | less\r' want:23 'type:G' 'want:5000' 'want:(END)' 'type:g' 'want:22' 'type:q' 'want:$'
ok "htop draws" "" $T open /terminal/open 'want:$' 'type:htop\r' 'want:F10' 'type:q' 'want:$'
ok "Ctrl+C stops a program" ended $T open /terminal/open 'want:$' 'type:sleep 1000; echo en""ded\r' sleep:1 'type:\x03' sleep:0.5 'type:echo en""ded\r' want:ended
ok "Ctrl+Z and fg" Stopped $T open /terminal/open 'want:$' 'type:sleep 1000\r' sleep:1 'type:\x1a' 'want:Stopped'
ok "nothing typed for over a minute" "alive" $T open /terminal/open 'want:$' sleep:80 'type:echo al""ive\r' want:alive
ok "the end by exit" "" $T open /terminal/open 'want:$' 'type:exit\r' 'over:closed'
none "nothing runs any more"

# The walls are those of the website: no other customer, no secrets, no root.
o=$($T open /terminal/open 'want:$' 'type:cat /home/veli/sites/veli.lab.test/public/index.html /etc/shadow /etc/gockpit/* /var/lib/gockpit/*; ls /home /run/gockpit; sudo -n id; echo fini""shed\r' want:finished sleep:0.3 2>&1); grep -q 'finished' <<<"$o" && ! grep -qi '</html>\|root:\$\|root:\*\|SQLite\|PRIVATE\|uid=0' <<<"$o" && echo "ok   it stays in its place" || no "reaches too much: $o"
o=$($T open /terminal/open 'want:$' 'type:ls -A /etc/gockpit /var/log/gockpit /run/gockpit /etc/gockpit/*; cat /etc/bind/panel*.conf /etc/postfix/panel/*; ls /var/lib/bind/* /var/cache/bind; echo fini""shed\r' want:finished sleep:0.3 2>&1); grep -q finished <<<"$o" && ! grep -q 'state\|certs\|keys\|engine.sock\|veli\|zone "\|\.db$' <<<"$o" && echo "ok   nor what the panel keeps about others" || no "sees too much: $o"
for p in /terminal/open /sites/$site/terminal/open; do ok "the shell is set up at ${p%/open}" "ls -l" $T open $p 'want:$' 'type:type ll\r' 'want:ls -l'; done
ok "no services without a password" "closed" $T open /terminal/open 'want:$' 'type:for p in 6379 11211 8443 8444; do (echo >/dev/tcp/127.0.0.1/$p) 2>/dev/null && echo $p op""en; done; echo clo""sed\r' want:closed sleep:0.3
o=$($T open /terminal/open 'want:$' 'type:for p in 6379 11211 8444; do (echo >/dev/tcp/127.0.0.1/$p) 2>/dev/null && echo $p op""en; done; echo clo""sed\r' want:closed 2>&1); grep -q '6379 open\|11211 open' <<<"$o" && no "a service is open: $o" || echo "ok   really none"
$T open /terminal/open 'want:$' 'type:sleep 30\r' sleep:4 >/dev/null 2>&1 & w=$!
sleep 2; u=$(systemctl list-units --no-legend 'gockpit-term-*' | awk '{print $1}' | head -1); is "it runs in the part of the customer" "ali" "$(systemctl show -p User --value "$u")"
echo "     $(systemctl show -p Slice --value "$u") $(cat /sys/fs/cgroup/$(systemctl show -p ControlGroup --value "$u")/memory.current) bytes"; wait $w

# The memory of the package is the limit, and only the greedy program dies.
g accounts limit ali@lab.test >/dev/null 2>&1
s=$(systemctl show -p Slice --value "$u"); s=${s:-gockpit-ali.slice}; old=$(systemctl show -p MemoryMax --value "$s"); systemctl set-property --runtime "$s" MemoryMax=200M MemorySwapMax=0
o=$($T open /terminal/open 'want:$' 'type:head -c 600m /dev/zero | tail | wc -c; echo co""de\r' want:code 'type:echo still he""re\r' 'want:still here' 2>&1); grep -q 'still here' <<<"$o" && echo "ok   a greedy program dies, the terminal stays" || no "memory: $o"
is "and it was the limit" yes "$(grep -q 'oom_kill [1-9]' /sys/fs/cgroup/$(systemctl show -p ControlGroup --value "$s")/memory.events && echo yes || cat /sys/fs/cgroup/$(systemctl show -p ControlGroup --value "$s")/memory.events)"
systemctl set-property --runtime "$s" MemoryMax=$old

# What was started ends with the terminal, also when it hides, and when the connection just breaks.
$T open /terminal/open 'want:$' 'type:(setsid nohup sleep 7771 >/dev/null 2>&1 &); nohup sleep 7772 >/dev/null 2>&1 &\r' sleep:1 drop
none "a broken connection ends it"
ok "nothing is left behind" 0 sh -c 'sleep 1; pgrep -cf "sleep 777[12]"; true'
is "and no terminal device" 0 "$(ps -eo tty,user | grep -c 'pts.*ali')"

# Switched off, paused, signed out, another password: at once.
gone() { local n=$1 why=$2; shift 2; $T open /terminal/open 'want:$' "over:$why" >/tmp/gone 2>&1 & local w=$!; sleep 2; "$@" >$L 2>&1; wait $w && echo "ok   $n ends it" || no "$n: $(cat /tmp/gone) $(tail -c 200 $L)"; }
gone "switching it off" "" g accounts terminal ali@lab.test off
is "and SSH too" 0 "$(getent passwd ali | grep -c /bin/bash)"
bad "opening it again" $T open /terminal/open sleep:1
g accounts terminal ali@lab.test on >/dev/null
gone "a pause" "" g accounts pause ali@lab.test
g accounts resume ali@lab.test >/dev/null; export COOKIE=$(enter ali@lab.test "$A") # a pause signs out
gone "another password" "" g password ali@lab.test
A=$(word ali@lab.test); export COOKIE=$(enter ali@lab.test "$A")
ok "and it works again" "" $T open /terminal/open 'want:$'
ORIGIN=https://evil.example bad "a foreign page" $T open /terminal/open sleep:1
K=$(g ai add Terminal --change --as ali@lab.test --json | grep -o 'gp_[A-Za-z0-9]*' | head -1); COOKIE= TOKEN=$K bad "an app password" $T open /terminal/open sleep:1
for n in $(g ai --as ali@lab.test | awk '/Terminal/{print $1}'); do g ai remove $n --as ali@lab.test >/dev/null; done
bad "the server for a customer" $T root 1 sleep:1

# Root, for administrators, after the password.
export PASSWORD=$(word admin@lab.test); export COOKIE=$(enter admin@lab.test "$PASSWORD")
ok "a terminal as root" "uid=0" $T root 1 'want:#' 'type:id\r' want:uid=0
PASSWORD=falsch bad "root with a wrong password" $T root 1 sleep:1
ok "root with a passkey, at a name of the panel" "uid=0" env AT=panel.lab.test:8443 $T passkey 1 'want:#' 'type:id\r' want:uid=0
bad "a passkey at a number" $T passkey 1 sleep:1
g accounts | grep -q bayi@lab.test || g accounts add bayi@lab.test --role reseller --name Bayi >/dev/null; b=$(g accounts --json | tr -d '\n ' | grep -o '"id":[0-9]*[^{}]*"email":"bayi@lab.test"' | grep -o '^"id":[0-9]*' | cut -d: -f2)
g addresses | grep -q panel.bayi.test || g api POST /signin/addresses "{\"user\":$b,\"name\":\"panel.bayi.test\"}" >$L 2>&1 || no "an address for a reseller: $(tail -c 300 $L)"
ok "at the own address of a reseller" "uid=0" env AT=panel.bayi.test:8443 $T root 1 'want:#' 'type:id\r' want:uid=0
ORIGIN=https://panel.bayi.test AT=panel.bayi.test:8443 bad "a website at that name" $T root 1 'want:#'
ok "root without a password" "" $T open /servers/1/terminal/open 'over:password'
$T root 1 'want:#' 'type:tmux new -d "sleep 7773"\r' sleep:1 drop; sleep 1; is "tmux goes on, as over SSH" 1 "$(pgrep -cxf 'sleep 7773')"; pkill -xf 'sleep 7773'
gockpit root-terminal off >/dev/null; ok "forbidden on the server itself" "" $T root 1 'over:root-terminal on'; gockpit root-terminal on >/dev/null
ok "and allowed again" "" $T root 1 'want:#'
unset COOKIE PASSWORD

ok "over the command line" "uid=" bash -c 'echo id | gockpit terminal --account ali@lab.test'
ok "a website over the command line" php.lab.test bash -c 'echo pwd | gockpit terminal php.lab.test'
g api GET /activity | grep -q 'terminal.open' && g api GET /activity | grep -q 'terminal.close' && echo "ok   the activity knows it" || no "nothing in the activity"
g api GET /activity | grep -q 'sleep 777' && no "the activity shows what was typed" || echo "ok   and not what was typed"
$T open /terminal/open sleep:0 2>/dev/null
# A restart of the engine leaves no terminal without a panel.
(sleep 8 | gockpit terminal --account ali@lab.test >/dev/null 2>&1) & sleep 2; kill -9 "$(systemctl show -p MainPID --value gockpit-engine)"; none "a killed engine tidies up when it comes back"; wait
late "the panel is there again" php.lab.test g sites
[ -s $fails ] && { echo; echo "$(wc -l < $fails) wrong"; exit 1; }; echo "all good"
