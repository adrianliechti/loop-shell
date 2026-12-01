#!/bin/bash
set -eu
gateway=$1
exec 6<>"/dev/tcp/$gateway/$2"
trap 'printf "error at line %d\n" "$LINENO" >&6' EXIT
IFS= read -r -d '' config <&6
eval "$config"
export XDG_RUNTIME_DIR=/run/user/1000 BROWSER=xdg-open LANG=${LANG:-C.UTF-8}
# A host locale that Debian lacks, such as macOS's LC_CTYPE=UTF-8, would make
# programs warn on every start. C.UTF-8 keeps the UTF-8 character set.
available=$(locale -a 2>/dev/null)
for name in LANG ${!LC_@}; do
    value=${!name} codeset=
    locale=${value%%@*}
    [[ $value == *@* ]] && modifier=@${value#*@} || modifier=
    if [[ $locale == *.* ]]; then
        codeset=${locale#*.}
        codeset=${codeset,,}
        locale=${locale%%.*}.${codeset//[^a-z0-9]/}
    fi
    grep -qxF -- "$locale$modifier" <<<"$available" || export "$name=C.UTF-8"
done

launcher=/run/kw-lower/mola-launch
cmd=("$launcher" "$workdir" - 0 0 "${command[@]}")
tty_path=-
if [[ $terminal == yes ]]; then
    # script allocates a controlling PTY. The launcher records its name for
    # the resize watcher.
    tty_path=/run/mola-tty-$2
    printf -v line '%q ' "$launcher" "$workdir" "$tty_path" "$rows" "$cols" "${command[@]}"
    cmd=(script --quiet --return --flush --echo always --command "exec $line" /dev/null)
fi

exec 7<"/dev/tcp/$gateway/$stdin_port" 8>"/dev/tcp/$gateway/$stdout_port" 9>"/dev/tcp/$gateway/$stderr_port"
# A PID namespace ties all descendants (including Bash jobs) to this session.
# Closing the control socket kills the namespace without affecting other shells.
# Bash ignores INT and QUIT for async commands. Restore both for the guest job.
# Keep a shell as namespace PID 1 to reap orphaned processes. If script
# adopts the tmux server, its exit can stall the PTY relay.
env --default-signal=INT,QUIT unshare --pid --fork --kill-child --mount-proc \
    /bin/bash -c '"$@"; exit $?' mola-init "${cmd[@]}" <&7 >&8 2>&9 6<&- 7<&- 8>&- 9>&- &
runner=$!
exec 7<&- 8>&- 9>&-
(
    while read -r rows cols; do
        [[ $tty_path != - ]] || continue
        while [[ ! -s $tty_path ]]; do sleep 0.05; done
        stty -F "$(cat "$tty_path")" rows "$rows" cols "$cols" 2>/dev/null || :
    done
    kill -KILL "$runner" 2>/dev/null || :
) <&6 6<&- &
watcher=$!
status=0
wait "$runner" || status=$?
kill "$watcher" 2>/dev/null || :
wait "$watcher" 2>/dev/null || :
if [[ $tty_path != - ]]; then rm -f "$tty_path"; fi
trap - EXIT
printf '%d\n' "$status" >&6
