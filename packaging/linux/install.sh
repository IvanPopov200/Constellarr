#!/bin/sh
# Installs or upgrades Constellarr from this unpacked release archive on Debian or Ubuntu; settings and data are kept.
set -eu

app=/opt/constellarr
data=/var/lib/constellarr
config=/etc/constellarr
here=$(cd "$(dirname "$0")" && pwd)
version=$(cat "$here/VERSION")
arch=$(cat "$here/ARCH")
staged=""
previous=""
switched=0

fail() {
	echo "install.sh: $*" >&2
	exit 1
}

cleanup() {
	if [ "$switched" -eq 1 ]; then
		if [ -n "$previous" ] && [ -d "$app/$previous" ]; then
			ln -sfn "$previous" "$app/current.new" && chown -h constellarr:constellarr "$app/current.new" && mv -T "$app/current.new" "$app/current" || true
			[ -f "$app/$previous/update-guard.sh" ] && install -m 755 -o constellarr -g constellarr "$app/$previous/update-guard.sh" "$app/update-guard.sh" || true
			[ -f "$app/$previous/constellarr.service" ] && install -m 644 "$app/$previous/constellarr.service" /etc/systemd/system/constellarr.service || true
			systemctl daemon-reload >/dev/null 2>&1 || true
			systemctl restart constellarr >/dev/null 2>&1 || true
		else
			systemctl stop constellarr >/dev/null 2>&1 || true
			systemctl disable -q constellarr >/dev/null 2>&1 || true
			rm -f "$app/current" "$app/update-guard.sh" /etc/systemd/system/constellarr.service || true
			systemctl daemon-reload >/dev/null 2>&1 || true
		fi
	fi
	[ -z "$staged" ] || rm -rf "$staged"
}
trap cleanup EXIT

[ "$(id -u)" -eq 0 ] || fail "run this as root, for example: sudo $0"
{ command -v apt-get && command -v systemctl; } >/dev/null || fail "Debian or Ubuntu with systemd is required"
[ "$(dpkg --print-architecture)" = "$arch" ] || fail "this archive is for $arch, but this system is $(dpkg --print-architecture)"
case "$here" in "$app"/*) fail "run install.sh from the unpacked release archive, not from $app" ;; esac

echo "Installing system packages"
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
icu=$(apt-cache search --names-only '^libicu[0-9]+$' | cut -d' ' -f1 | sort -V | tail -n 1)
[ -n "$icu" ] || fail "no ICU library package is available from apt"
apt-get install -y -q --no-install-recommends ca-certificates curl openssl par2 ffmpeg python3 python3-venv "$icu"

getent passwd constellarr >/dev/null || useradd --system --user-group --home-dir "$data" --shell /usr/sbin/nologin constellarr
install -d -m 700 -o constellarr -g constellarr "$data"
install -d -m 750 -g constellarr "$config"
[ -e "$config/constellarr.env" ] || install -m 640 -g constellarr "$here/constellarr.env" "$config/constellarr.env"
[ -e /srv/constellarr ] || install -d -m 755 -o constellarr -g constellarr /srv/constellarr

echo "Installing Constellarr $version"
install -d -m 755 -o constellarr -g constellarr "$app" "$app/releases"
chown constellarr:constellarr "$app" "$app/releases"
previous=$(readlink "$app/current" || true)
# Always stage into a non-existing directory so neither the active release nor the rollback release is deleted before readiness passes.
if [ -e "$app/releases/$version" ]; then
	release=$(mktemp -d "$app/releases/$version.XXXXXX")
	chmod 755 "$release"
	slot=${release##*/}
else
	slot=$version
	release="$app/releases/$slot"
	install -d -m 755 "$release"
fi
staged=$release
cp -R "$here/." "$release/"
python3 -m venv "$release/subtitle-tools"
"$release/subtitle-tools/bin/pip" install -q --disable-pip-version-check --no-cache-dir -r "$release/requirements-subtitles.txt"
chown -R constellarr:constellarr "$release"
if [ -n "$previous" ] && [ -d "$app/$previous" ]; then
	chown -R constellarr:constellarr "$app/$previous"
fi

health_url() {
	addr=$(sed -n 's/^HTTP_ADDR=//p' "$config/constellarr.env" | tail -n 1 | tr -d "\"' ")
	case "$addr" in
		"") addr="127.0.0.1:8080" ;;
		:*) addr="127.0.0.1$addr" ;;
		0.0.0.0:*) addr="127.0.0.1:${addr#0.0.0.0:}" ;;
		"[::]:"*) addr="[::1]:${addr#\[::\]:}" ;;
	esac
	printf 'http://%s/healthz' "$addr"
}

wait_ready() {
	url=$(health_url)
	i=0
	while [ "$i" -lt 30 ]; do
		if systemctl is-active -q constellarr && curl -g -fsS --max-time 2 "$url" >/dev/null 2>&1; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

switched=1
rm -f "$app/.pending-update" "$app/.update-handoff"
install -m 755 -o constellarr -g constellarr "$release/update-guard.sh" "$app/update-guard.sh"
ln -sfn "releases/$slot" "$app/current.new"
chown -h constellarr:constellarr "$app/current.new"
mv -T "$app/current.new" "$app/current"
install -m 644 "$release/constellarr.service" /etc/systemd/system/constellarr.service
systemctl daemon-reload
systemctl enable -q constellarr
systemctl restart constellarr

if ! wait_ready; then
	journalctl -u constellarr -n 20 --no-pager >&2 || true
	if [ -n "$previous" ] && [ -d "$app/$previous" ]; then
		fail "Constellarr $version did not become ready; rolling back to $previous (restore your pre-upgrade backup if the database schema changed)"
	fi
	fail "Constellarr $version did not become ready; the log above explains why"
fi
rm -f "$app/.last-update-error"
switched=0
staged=""

# The release it replaced stays for rollback; older ones are removed.
for old in "$app"/releases/*; do
	[ -e "$old" ] || continue
	case "releases/${old##*/}" in "releases/$slot" | "$previous") ;; *) rm -rf "$old" ;; esac
done

address=$(sed -n 's/^HTTP_ADDR=//p' "$config/constellarr.env" | tail -n 1 | tr -d "\"'")
echo "Constellarr $version is running on ${address:-127.0.0.1:8080}. Settings: $config/constellarr.env"
