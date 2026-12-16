#!/bin/sh
# Fixed demonstration responses. No input is executed.
case "$1" in
    ops@web01) age='18 days, 4 hours';  disk='  80G   24G   56G  30%' ;;
    ops@web02) age='12 days, 7 hours';  disk='  80G   32G   48G  40%' ;;
    ops@web03) age='6 days, 9 hours';   disk=' 120G   72G   48G  60%' ;;
    ops@web04) age='23 days, 2 hours';  disk=' 120G   30G   90G  25%' ;;
    *) exit 1 ;;
esac
while true; do
    printf '%s:~$ ' "$1"
    IFS= read -r input || exit
    case "$input" in
        hostname) printf '%s\n' "${1#*@}" ;;
        'uptime -p') printf 'up %s\n' "$age" ;;
        'df -h /') printf 'Filesystem  Size  Used Avail Use%% Mounted on\n/dev/vda1  %s /\n' "$disk" ;;
        *) exit 1 ;;
    esac
done
