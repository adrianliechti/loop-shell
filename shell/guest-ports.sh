#!/bin/bash
# Reports the guest's listening TCP ports to the host, which opens each on
# its own loopback. A service bound only to the guest's loopback gets a relay
# on the guest address, where the host connects.
gateway=$1 port=$2 guest=$3
exec 4<>"/dev/tcp/$gateway/$port" || exit 1
declare -A any loop relay
last=
while :; do
    any=() loop=()
    while read -r _ addr _ state _; do
        [[ $state == 0A ]] || continue
        p=$((16#${addr#*:}))
        if [[ ${addr%:*} == ??????7F ]]; then
            loop[$p]=1
        elif [[ -z ${relay[$p]-} ]]; then
            any[$p]=1
        fi
    done </proc/net/tcp
    for p in "${!relay[@]}"; do
        if [[ -z ${loop[$p]-} ]] || ! kill -0 "${relay[$p]}" 2>/dev/null; then
            kill "${relay[$p]}" 2>/dev/null
            unset "relay[$p]"
        fi
    done
    for p in "${!loop[@]}"; do
        [[ -n ${any[$p]-} || -n ${relay[$p]-} ]] && continue
        perl /run/kw-lower/mola-relay "$guest" "$p" </dev/null >/dev/null 2>&1 &
        relay[$p]=$!
    done
    ports="${!any[*]} ${!loop[*]}"
    if [[ $ports != "$last" ]]; then
        printf '%s\n' "$ports" >&4 || exit 0
        last=$ports
    fi
    # The host sends nothing. A read that times out paces the loop without
    # starting a process, and end of file means the host has stopped.
    read -r -t 1 -u 4 _
    (( $? > 128 )) || exit 0
done
