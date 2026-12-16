#!/bin/sh
set -eu

version=2.6.0
case "${TARGETARCH:-$(uname -m)}" in
    amd64|x86_64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) echo "No LAPSE release for this architecture" >&2; exit 1 ;;
esac
if ldd --version 2>&1 | grep -q musl; then arch=musl-$arch; fi
case "$arch" in
    amd64)      sha=641c6f578c34d203125eba7c4fb82abd453ead7c59df9c23887083e7ebab5577 ;;
    arm64)      sha=c6182efc48413176181562e296b494a27ee7833ade697ac91cd1ec8c626d1736 ;;
    musl-amd64) sha=c26e1f44d0291912e1d24398b1d66ae6e8a5b90c3d927ca358b9c03cb5c6b85c ;;
    musl-arm64) sha=8b3271090df9487e143ea7bea08b387361b42b0f90d3acd9a901b410b9097242 ;;
esac

mkdir -p "$1"
cd "$1"
if [ -x lapse ] && echo "$sha  lapse" | sha256sum -c - >/dev/null 2>&1; then exit 0; fi
file=$(mktemp lapse.XXXXXX)
trap 'rm -f "$file"' EXIT
url="https://github.com/Schwponaco-org/lapse/releases/download/v$version/lapse-linux-$arch"
wget -q -T 60 -O "$file" "$url" || { echo "Could not download $url" >&2; exit 1; }
echo "$sha  $file" | sha256sum -c - >/dev/null
chmod 755 "$file"
[ "$(./"$file" --version)" = "$version" ] || { echo "Expected LAPSE $version" >&2; exit 1; }
mv "$file" lapse
echo "Installed LAPSE $version (linux-$arch)"
