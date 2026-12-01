#!/bin/bash
# PID 1 after the Roomette initramfs has mounted the Debian overlay.
set -eu
bb=/run/kw-lower/bin/busybox
trap 'echo "Debian guest setup failed" >&2; exec "$bb" halt -f' EXIT
source /run/kw-lower/mola-config
grep -qx upper=data /run/kw-base || { cat /run/kw-base >&2; exit 1; }
/usr/lib/kw/rc
/usr/lib/kw/net
# A blocked lock request polls the host again after locktimeout seconds.
share=trans=tcp,version=9p2000.L,msize=65536,cache=none,noxattr,nodev,nosuid,locktimeout=1
mount -t 9p -o "port=564,$share" "$gateway" /home/user
# A removable drive can disappear after the host opened it.
for port in "${!drives[@]}"; do
    mkdir -p "${drives[$port]}"
    mount -t 9p -o "port=$port,$share" "$gateway" "${drives[$port]}" ||
        echo "Could not mount ${drives[$port]}" >&2
done
# Sockets and other runtime files go here, as under systemd-logind, rather
# than into the shared home.
install -d -m 700 -o user -g user /run/user/1000
/bin/bash /run/kw-lower/mola-ports "$gateway" "$ports_port" "$guest_ip" 5<&- &
export HOME=/home/user USER=user LOGNAME=user SHELL=/bin/bash
exec 5<"/dev/tcp/$gateway/10000"
while IFS= read -r port <&5; do
    [[ $port != 0 ]] || break
    /bin/bash /run/kw-lower/mola-session "$gateway" "$port" 5<&- &
done
exec 5<&-
trap - EXIT
cd /
/usr/lib/kw/shutdown
exec "$bb" poweroff -f
