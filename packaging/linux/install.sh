#!/bin/sh
# Installs or upgrades Constellarr from this unpacked release archive on Debian or Ubuntu; settings and data are kept.
set -eu

app=/opt/constellarr
data=/var/lib/constellarr
config=/etc/constellarr
unit=/etc/systemd/system/constellarr.service
guard=/usr/local/libexec/constellarr-update-guard
here=$(cd "$(dirname "$0")" && pwd)
version=$(cat "$here/VERSION")
arch=$(cat "$here/ARCH")
src_stage=""
staged=""
previous=""
switched=0
had_prev_unit=0
had_prev_guard=0

fail() {
	echo "install.sh: $*" >&2
	exit 1
}

valid_rel() {
	case "$1" in
		releases/*)
			case "$1" in *..*|releases/*/*) return 1 ;; esac
			return 0 ;;
		*) return 1 ;;
	esac
}

cleanup() {
	if [ "$switched" -eq 1 ]; then
		if [ -n "$previous" ] && valid_rel "$previous"; then
			runuser -u constellarr -- sh -eu -c 'if [ -d "$1/$2" ]; then ln -sfn "$2" "$1/current.new" && mv -T "$1/current.new" "$1/current"; fi' sh "$app" "$previous" >/dev/null 2>&1 || true
			if [ "$had_prev_guard" -eq 1 ] && [ -f "$config/update-guard.sh.prev" ]; then
				install -m 755 -o root -g root "$config/update-guard.sh.prev" "$guard" || true
			fi
			if [ "$had_prev_unit" -eq 1 ] && [ -f "$config/constellarr.service.prev" ]; then
				install -m 644 -o root -g root "$config/constellarr.service.prev" "$unit" || true
			fi
			systemctl daemon-reload >/dev/null 2>&1 || true
			systemctl restart constellarr >/dev/null 2>&1 || true
		else
			systemctl stop constellarr >/dev/null 2>&1 || true
			systemctl disable -q constellarr >/dev/null 2>&1 || true
			runuser -u constellarr -- rm -f "$app/current" >/dev/null 2>&1 || true
			rm -f "$unit" "$guard" || true
			systemctl daemon-reload >/dev/null 2>&1 || true
		fi
	fi
	[ -z "$staged" ] || runuser -u constellarr -- rm -rf "$staged" >/dev/null 2>&1 || true
	[ -z "$src_stage" ] || rm -rf "$src_stage" || true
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
[ ! -L "$app" ] || fail "$app must not be a symlink"
if [ ! -e "$app" ]; then
	install -d -m 755 -o constellarr -g constellarr "$app"
elif [ ! -d "$app" ]; then
	fail "$app must be a directory"
else
	# Safely migrate legacy root-owned /opt/constellarr installs to constellarr:constellarr using dir_fd + O_NOFOLLOW/fchown while root still owns the parent.
	python3 - "$app" <<'PY'
import errno, os, pwd, stat, sys

app = sys.argv[1]
pw = pwd.getpwnam("constellarr")
uid, gid = pw.pw_uid, pw.pw_gid
dir_flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW

def chown_root_tree(dfd):
    if os.fstat(dfd).st_uid != 0:
        return
    for name in os.listdir(dfd):
        st = os.lstat(name, dir_fd=dfd)
        if st.st_uid != 0:
            continue
        if stat.S_ISDIR(st.st_mode):
            cfd = os.open(name, dir_flags, dir_fd=dfd)
            try:
                chown_root_tree(cfd)
            finally:
                os.close(cfd)
        else:
            os.chown(name, uid, gid, dir_fd=dfd, follow_symlinks=False)
    os.fchown(dfd, uid, gid)

app_fd = os.open(app, dir_flags)
try:
    if os.fstat(app_fd).st_uid != 0:
        sys.exit(0)
    try:
        rel_fd = os.open("releases", dir_flags, dir_fd=app_fd)
    except OSError as exc:
        if exc.errno != errno.ENOENT:
            raise
    else:
        try:
            chown_root_tree(rel_fd)
        finally:
            os.close(rel_fd)
    try:
        cur_st = os.lstat("current", dir_fd=app_fd)
    except FileNotFoundError:
        pass
    else:
        if stat.S_ISLNK(cur_st.st_mode) and cur_st.st_uid == 0:
            os.chown("current", uid, gid, dir_fd=app_fd, follow_symlinks=False)
    os.fchown(app_fd, uid, gid)
finally:
    os.close(app_fd)
PY
fi

# Copy the unpacked archive into a root-owned temp dir readable by constellarr so staging runs unprivileged.
src_stage=$(mktemp -d /tmp/constellarr-install.XXXXXX)
cp -R "$here/." "$src_stage/"
chgrp -R constellarr "$src_stage"
chmod 750 "$src_stage"
chmod -R g+rX "$src_stage"

previous=$(runuser -u constellarr -- sh -c 'readlink "$1/current" 2>/dev/null || true' sh "$app")
if [ -n "$previous" ] && ! valid_rel "$previous"; then
	previous=""
fi

# Always stage into a new directory as constellarr so root never writes or runs pip inside a constellarr-owned parent.
release=$(runuser -u constellarr -- sh -eu -c '
app=$1; version=$2; src=$3
[ ! -L "$app/releases" ] || { echo "install.sh: $app/releases must not be a symlink" >&2; exit 1; }
mkdir -p -m 755 "$app/releases"
if [ -e "$app/releases/$version" ]; then
	release=$(mktemp -d "$app/releases/$version.XXXXXX")
	chmod 755 "$release"
else
	release="$app/releases/$version"
	mkdir -m 755 "$release"
fi
trap '\''rm -rf "$release"'\'' EXIT
cp -R "$src/." "$release/" >&2
python3 -m venv "$release/subtitle-tools" >&2
"$release/subtitle-tools/bin/python3" -m pip install -q --disable-pip-version-check --no-cache-dir -r "$release/requirements-subtitles.txt" >&2
trap - EXIT
printf "%s" "$release"
' sh "$app" "$version" "$src_stage")
staged=$release
slot=${release##*/}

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

# Save the previous root-owned unit and rollback guard before installing the new ones directly from $here.
if [ -f "$unit" ]; then
	install -m 644 -o root -g root "$unit" "$config/constellarr.service.prev"
	had_prev_unit=1
fi
if [ -f "$guard" ]; then
	install -m 755 -o root -g root "$guard" "$config/update-guard.sh.prev"
	had_prev_guard=1
fi

switched=1
install -d -m 755 -o root -g root /usr/local/libexec
install -m 755 -o root -g root "$here/update-guard.sh" "$guard"
install -m 644 -o root -g root "$here/constellarr.service" "$unit"
runuser -u constellarr -- sh -eu -c '
app=$1; slot=$2
rm -f "$app/.pending-update" "$app/.update-handoff" "$app/update-guard.sh"
ln -sfn "releases/$slot" "$app/current.new"
mv -T "$app/current.new" "$app/current"
' sh "$app" "$slot"
systemctl daemon-reload
systemctl enable -q constellarr

if ! systemctl restart constellarr || ! wait_ready; then
	journalctl -u constellarr -n 20 --no-pager >&2 || true
	if [ -n "$previous" ] && [ -d "$app/$previous" ]; then
		fail "Constellarr $version did not become ready; rolling back to $previous (restore your pre-upgrade backup if the database schema changed)"
	fi
	fail "Constellarr $version did not become ready; the log above explains why"
fi
switched=0
staged=""

# Remove stale update errors and prune releases older than current and its rollback predecessor as constellarr.
runuser -u constellarr -- sh -eu -c '
app=$1; slot=$2; previous=$3
rm -f "$app/.last-update-error"
for old in "$app"/releases/*; do
	[ -e "$old" ] || continue
	case "releases/${old##*/}" in "releases/$slot" | "$previous") ;; *) rm -rf "$old" ;; esac
done
' sh "$app" "$slot" "$previous"

address=$(sed -n 's/^HTTP_ADDR=//p' "$config/constellarr.env" | tail -n 1 | tr -d "\"'")
echo "Constellarr $version is running on ${address:-127.0.0.1:8080}. Settings: $config/constellarr.env"
