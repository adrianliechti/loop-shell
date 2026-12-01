#!/bin/bash
# PID 1 after the Roomette initramfs has mounted the Debian overlay.
set -eu
bb=/run/kw-lower/bin/busybox
trap 'echo "Debian session setup failed" >&2; exec "$bb" halt -f' EXIT
source /run/kw-lower/mola-config
grep -qx upper=data /run/kw-base || { cat /run/kw-base >&2; exit 1; }
/usr/lib/kw/rc
/usr/lib/kw/net
share=trans=tcp,version=9p2000.L,msize=65536,cache=none,noxattr,nodev,nosuid
mount -t 9p -o "port=564,$share" "$gateway" /home/user
# A removable drive can disappear after the host opened it. Keep the session.
for port in "${!drives[@]}"; do
    mkdir -p "${drives[$port]}"
    mount -t 9p -o "port=$port,$share" "$gateway" "${drives[$port]}" ||
        echo "Could not mount ${drives[$port]}" >&2
done
export HOME=/home/user USER=user LOGNAME=user SHELL=/bin/bash
launcher=/run/kw-lower/mola-launch
if [[ $terminal == yes ]]; then
    # script allocates a controlling PTY. Record its name before handing
    # it to Bash so the resize stream can update the foreground job.
    (
        while [[ ! -s /run/mola-tty ]]; do sleep 0.05; done
        slave=$(cat /run/mola-tty)
        while read -r rows cols; do
            stty -F "$slave" rows "$rows" cols "$cols" || break
        done <"/dev/tcp/$gateway/10003"
    ) &
    cmd=(script --quiet --return --flush --echo always --command "exec $launcher" /dev/null)
else
    cmd=("$launcher")
fi
# Open each channel before running the program. A connection failure is a
# setup failure and cannot be confused with the program's exit code.
exec 7<"/dev/tcp/$gateway/10000" 8>"/dev/tcp/$gateway/10001" 9>"/dev/tcp/$gateway/10002"
status=0
"${cmd[@]}" <&7 >&8 2>&9 7<&- 8>&- 9>&- || status=$?
exec 7<&- 8>&- 9>&-
cd /
/usr/lib/kw/shutdown
printf 'mola %d\n' "$status" > /dev/wdc
sync
exec "$bb" poweroff -f
