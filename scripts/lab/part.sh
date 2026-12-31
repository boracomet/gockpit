#!/bin/bash
# part.sh FILE [FROM]: only one of the files of check.sh, from the part whose name begins with FROM on. For work on it.
cd "$(dirname "$0")" || exit 1
. ./lib.sh; : > $fails; T=$(date +%s); H=/home/ali/sites
part() { echo "== $1 ($(( $(date +%s) - T )) s)"; }
. <(awk -v from="part \"${2:-}" '/^part / && index($0, from) == 1 {on=1} on || /^[a-zA-Z_]+\(\)/' "$1")
echo; cat $fails; [ ! -s $fails ]
