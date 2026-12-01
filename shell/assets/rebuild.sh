#!/bin/sh
set -eu
umask 022

if [ "$#" -ne 3 ]; then
    echo "Usage: $0 ROOMETTE_MODULE UPSTREAM_DEBIAN_EROFS OUTPUT_DIR" >&2
    exit 2
fi
if [ "$(id -u)" -ne 0 ]; then
    echo "Run as root to preserve filesystem ownership and permissions." >&2
    exit 2
fi

bundle=$1/bundle
source_image=$2
output=$3
# Roomette pins no Debian image. The upstream release and checksum come from
# the release.txt beside this script.
read -r tag source_sha _ < "$(dirname -- "$0")/release.txt"
printf '%s  %s\n' "$source_sha" "$source_image" | sha256sum -c -

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
root=$work/root
fsck.erofs --xattrs --preserve --extract="$root" "$source_image"

# Keep the installed-package database and the directories APT uses at runtime.
apt_conf=$root/etc/apt/apt.conf.d
dpkg=$root/var/lib/dpkg
for dir in "$root/var/lib/apt/lists" "$root/var/cache/apt" "$root/var/log"; do
    find "$dir" -type f -delete
    find "$dir" -type d -exec touch -r "$apt_conf/90kw" {} +
done
rm -f -- "$dpkg/available" "$dpkg/"*-old
cat > "$apt_conf/99mola" <<'EOF'
Dir::Cache::pkgcache "";
Dir::Cache::srcpkgcache "";
EOF
touch -r "$apt_conf/90kw" "$apt_conf/99mola" "$apt_conf" "$dpkg"

image=$work/debian.erofs
echo "Repacking the Debian image..."
mkfs.erofs --quiet --workers=1 -b4096 -Lkwroot -zzstd,level=12 -C65536 \
    -Efragments,ztailpacking -T0 --mkfs-time \
    -U00000000-0000-0000-0000-000000000000 "$image" "$root"
fsck.erofs --extract "$image"

gzip -n -9 -c "$bundle/roomette.wasm" > "$work/roomette.wasm.gz"
image_sha=$(sha256sum < "$image")
printf '%s %s %s\n' "$tag" "$source_sha" "${image_sha%% *}" > "$work/release.txt"

mkdir -p -- "$output"
mv -- "$image" "$work/roomette.wasm.gz" "$work/release.txt" "$output/"
