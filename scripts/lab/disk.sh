#!/bin/bash
# disk.sh: disk operations and disk speed per customer, measured. The homes have to be on a real disk:
#   scripts/lab/up.sh gkio debian:13 -v gkio-home:/home && docker exec gkio bash /root/lab/disk.sh
. "$(dirname "$0")/lib.sh"
ready
top=/sys/fs/cgroup/gockpit.slice/gockpit-yavas.slice
# took COMMAND: tenths of a second it needs inside the site
took() { local a b; a=$(date +%s%N); g run disk.lab.test "$1" >/tmp/took 2>&1 || no "run: $(tail -c 300 /tmp/took)"; b=$(date +%s%N); echo $(( (b - a) / 100000000 )); }
between() { [ "$2" -ge "$3" ] && [ "$2" -le "$4" ] && echo "ok   $1: $(( $2 / 10 )).$(( $2 % 10 )) s" || no "$1: $2 tenths, expected $3 to $4"; }
big='dd if=/dev/zero of=a bs=1M count=20 oflag=direct'; small='dd if=/dev/zero of=b bs=4k count=500 oflag=direct'
if g plans | grep -q Yavas; then g plans set Yavas --iops 100 --io 5 --ram 1G --cpu 100 >/dev/null; else
	ok package Saved g plans add Yavas --iops 100 --io 5 --ram 1G
	bad too-few g plans add Hic --iops 10
	ok account Password g accounts add yavas@lab.test --plan Yavas --account yavas
	ok site "" g sites add disk.lab.test --static --user yavas@lab.test
fi
ok server '"speed":true' bash -c 'gockpit servers --json | tr -d " \n"'
g run disk.lab.test "sleep 60" >/dev/null 2>&1 & # limits have to change while programs run
sleep 2
ok kernel "riops=100 wiops=100" bash -c "tr ' ' '\n' < $top/io.max | grep iops | sort | paste -sd' '"
between "20 MB at 5 MB/s" "$(took "$big")" 30 70
between "500 writes at 100 a second" "$(took "$small")" 40 80
ok change Saved g plans set Yavas --iops 200 --io off; late "new limit" "rbps=max wbps=max riops=200 wiops=200" cat $top/io.max
between "500 writes at 200 a second" "$(took "$small")" 20 45
ok open Saved g plans set Yavas --iops off; late "limits are gone" none bash -c "grep -q '=[0-9]' $top/io.max && cat $top/io.max || echo none"
between "20 MB without a limit" "$(took "$big")" 0 15; between "500 writes without a limit" "$(took "$small")" 0 15
ok closed Saved g plans set Yavas --iops 200 --ram 512M --cpu 50; late "limit is back" "riops=200" cat $top/io.max
late "memory follows" 536870912 cat $top/memory.max; late "processor follows" "50000 100000" cat $top/cpu.max
ok list "200 IOPS" g plans
bad used-package g plans remove Yavas --yes
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
