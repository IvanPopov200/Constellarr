#!/bin/sh
# Installs or upgrades Constellarr from this unpacked release archive on Debian or Ubuntu; settings and data are kept.
set -eu

app=/opt/constellarr
data=/var/lib/constellarr
config=/etc/constellarr
here=$(cd "$(dirname "$0")" && pwd)
version=$(cat "$here/VERSION")
arch=$(cat "$here/ARCH")

fail() {
	echo "install.sh: $*" >&2
	exit 1
}

[ "$(id -u)" -eq 0 ] || fail "run this as root, for example: sudo $0"
{ command -v apt-get && command -v systemctl; } >/dev/null || fail "Debian or Ubuntu with systemd is required"
[ "$(dpkg --print-architecture)" = "$arch" ] || fail "this archive is for $arch, but this system is $(dpkg --print-architecture)"
case "$here" in "$app"/*) fail "run install.sh from the unpacked release archive, not from $app" ;; esac

echo "Installing system packages"
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
icu=$(apt-cache search --names-only '^libicu[0-9]+$' | cut -d' ' -f1 | sort -V | tail -n 1)
[ -n "$icu" ] || fail "no ICU library package is available from apt"
apt-get install -y -q --no-install-recommends ca-certificates openssl par2 ffmpeg python3 python3-venv "$icu"

getent passwd constellarr >/dev/null || useradd --system --user-group --home-dir "$data" --shell /usr/sbin/nologin constellarr
install -d -m 700 -o constellarr -g constellarr "$data"
install -d -m 750 -g constellarr "$config"
[ -e "$config/constellarr.env" ] || install -m 640 -g constellarr "$here/constellarr.env" "$config/constellarr.env"
downloads=$(sed -n 's/^DOWNLOAD_DIR=//p' "$config/constellarr.env" | tail -n 1)
[ -z "$downloads" ] || [ -e "$downloads" ] || install -d -m 755 -o constellarr -g constellarr "$downloads"

echo "Installing Constellarr $version"
release="$app/releases/$version"
previous=$(readlink "$app/current" || true)
# Reinstalling the running version replaces its files, so it stops first.
[ "$previous" != "releases/$version" ] || systemctl stop constellarr
rm -rf "$release"
install -d -m 755 "$app/releases"
cp -R "$here" "$release"
python3 -m venv "$release/subtitle-tools"
"$release/subtitle-tools/bin/pip" install -q --disable-pip-version-check --no-cache-dir -r "$release/requirements-subtitles.txt"
ln -sfn "releases/$version" "$app/current.new"
mv -T "$app/current.new" "$app/current"

install -m 644 "$release/constellarr.service" /etc/systemd/system/constellarr.service
systemctl daemon-reload
systemctl enable -q constellarr
systemctl restart constellarr
sleep 3
if ! systemctl is-active -q constellarr; then
	journalctl -u constellarr -n 20 --no-pager >&2 || true
	fail "Constellarr did not start; the log above explains why"
fi

# The release it replaced stays for rollback; older ones are removed.
if [ "$previous" != "releases/$version" ]; then
	for old in "$app"/releases/*; do
		case "releases/${old##*/}" in "releases/$version" | "$previous") ;; *) rm -rf "$old" ;; esac
	done
fi
address=$(sed -n 's/^HTTP_ADDR=//p' "$config/constellarr.env" | tail -n 1)
echo "Constellarr $version is running on ${address:-127.0.0.1:8080}. Settings: $config/constellarr.env"
