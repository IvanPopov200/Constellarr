#!/usr/bin/env bash
# Installs a native release archive on a disposable systemd container, then checks the service, its helpers, a reboot, and upgrades.
# Usage: tests/native-install.sh constellarr-<version>-linux-<arch>.tar.gz [debian:bookworm]
set -euo pipefail
archive=$(realpath "$1")
base=${2:-debian:bookworm}
dir=$(basename "$archive" .tar.gz)
read -r -a docker <<< "${DOCKER:-docker}"
name=constellarr-native-$$
trap '"${docker[@]}" rm -f "$name" >/dev/null 2>&1; "${docker[@]}" rmi "$name" >/dev/null 2>&1 || true' EXIT
printf 'FROM %s\nRUN apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv ca-certificates\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' "$base" |
  "${docker[@]}" build -q -t "$name" - >/dev/null
"${docker[@]}" run -d --name "$name" --privileged "$name" >/dev/null
on() { "${docker[@]}" exec "$name" "$@"; }
boot() {
  on systemctl is-system-running --wait >/dev/null || true
  on sh -c 'for i in $(seq 90); do curl -fs http://127.0.0.1:8080/healthz >/dev/null && exit; sleep 1; done; journalctl -u constellarr --no-pager | tail -n 30; exit 1'
}
api=http://127.0.0.1:8080/api/v1
"${docker[@]}" cp "$archive" "$name:/root/$dir.tar.gz"
on systemctl is-system-running --wait >/dev/null || true
on sh -c "cd /root && tar xzf '$dir.tar.gz' && './$dir/install.sh'"
boot
on curl -fsS -c /root/session -H 'Content-Type: application/json' -d "{\"name\":\"admin\",\"password\":\"$(openssl rand -hex 24)\"}" "$api/auth/setup" >/dev/null
on curl -fsS -b /root/session "$api/operations/updates" | jq -e '.install == "native"'
on sh -c 'test "$(stat -c "%a %U" /var/lib/constellarr)" = "700 constellarr" && test "$(stat -c "%U" /var/lib/constellarr/constellarr.db)" = "constellarr" && test "$(stat -c "%U" /srv/constellarr)" = "constellarr"'
on runuser -u constellarr -- env PATH=/opt/constellarr/current/subtitle-tools/bin:/usr/bin:/bin sh -c 'par2 --version | head -n 1; ffmpeg -version | head -n 1; ffprobe -version | head -n 1; ffsubsync --version'
# The catalog comes from the bundled glibc Prowlarr worker, which needs ICU and OpenSSL from the system.
on curl -fsS --retry 60 --retry-all-errors --retry-delay 5 --max-time 50 -b /root/session "$api/torrent-sources/private-catalog" |
  jq -e 'any(.entries[]; .name == "AnimeBytes")' >/dev/null
on curl -fsS -b /root/session "$api/torrent-sources/private-catalog/animebytes" | jq -e 'any(.fields[]; .type == "password")' >/dev/null

"${docker[@]}" restart "$name" >/dev/null
boot
on curl -fsS -b /root/session "$api/auth/status" | jq -e '.authenticated and (.setupRequired == false)'

on "/root/$dir/install.sh"
on sh -c "cp -R '/root/$dir' /root/next && echo v99.0.0 > /root/next/VERSION && /root/next/install.sh"
boot
on curl -fsS -b /root/session "$api/auth/status" | jq -e '.authenticated'
on sh -c 'test "$(readlink /opt/constellarr/current)" = releases/v99.0.0 && test "$(ls -1 /opt/constellarr/releases | wc -l)" -eq 2'
echo "The native install, its helpers, a reboot, a reinstall and an upgrade passed on $base."
