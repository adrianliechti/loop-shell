#!/bin/bash
set -eu
source /run/kw-lower/loop-config
if [[ $terminal == yes ]]; then
    stty rows "$rows" cols "$cols"
    tty > /run/loop-tty
fi
exec setpriv --reuid=user --regid=user --init-groups /bin/bash -c 'cd -- "$1" || exit 1; shift; exec "$@"' loop-shell "$workdir" "${command[@]}"
