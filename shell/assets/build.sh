#!/bin/sh
# Builds debian.erofs with Docker (Dockerfile) and records its SHA-256 in
# debian.erofs.sha256. Run it from anywhere. Docker must run arm64 Linux
# programs: natively on Apple silicon and ARM64 Linux, through its emulation
# elsewhere.
set -eu
umask 022
cd "$(dirname -- "$0")"

snapshot=$(sed -n 's/^ARG DEBIAN_SNAPSHOT=//p' Dockerfile)
# The snapshot's time, for every file and for /etc/shadow.
epoch=$(date -u -d "$(printf '%s' "$snapshot" | sed 's/^\(....\)\(..\)\(..\)T.*/\1-\2-\3/')" +%s 2>/dev/null) ||
    epoch=$(date -u -j -f %Y%m%dT%H%M%SZ "$snapshot" +%s)

out=$(mktemp -d)
trap 'rm -rf -- "$out"' EXIT
docker buildx build --build-arg SOURCE_DATE_EPOCH="$epoch" --target image \
    --output "type=local,dest=$out" "$@" .
mv -- "$out/debian.erofs" debian.erofs

if command -v sha256sum >/dev/null; then sha256sum debian.erofs; else shasum -a 256 debian.erofs; fi > debian.erofs.sha256
cat debian.erofs.sha256
