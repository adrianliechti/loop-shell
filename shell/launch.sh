#!/bin/bash
set -eu
workdir=$1
if [[ $2 != - ]]; then
    stty rows "$3" cols "$4"
    tty > "$2"
fi
shift 4
exec setpriv --reuid=user --regid=user --init-groups /bin/bash -c 'cd -- "$1" || exit 1; shift; exec "$@"' mola "$workdir" "$@"
