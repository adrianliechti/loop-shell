#!/bin/bash
set -eu
source /run/kw-lower/mola-config
if [[ $terminal == yes ]]; then
    stty rows "$rows" cols "$cols"
    tty > /run/mola-tty
fi
exec setpriv --reuid=user --regid=user --init-groups /bin/bash -c 'cd -- "$1" || exit 1; shift; exec "$@"' mola "$workdir" "${command[@]}"
