#!/usr/bin/env bash
# Installs a native release archive on a disposable systemd container, then checks the service, its helpers, a reboot, in-app self-update, rollback, and manual upgrades.
# Usage: tests/native-install.sh constellarr-<version>-linux-<arch>.tar.gz [debian:bookworm] [newer-archive.tar.gz]
set -euo pipefail
archive=$(realpath "$1")
base=${2:-debian:bookworm}
upgrade_archive=${3:-}
[ -z "$upgrade_archive" ] || upgrade_archive=$(realpath "$upgrade_archive")
dir=$(basename "$archive" .tar.gz)
read -r -a docker <<< "${DOCKER:-docker}"
name=constellarr-native-$$
cleanup() {
  rc=$?
  if [ "$rc" -ne 0 ]; then
    "${docker[@]}" exec "$name" sh -c 'journalctl -u constellarr --no-pager | tail -n 80; ls -la /opt/constellarr /opt/constellarr/releases; cat /opt/constellarr/.last-update-error 2>/dev/null || true' >&2 || true
  fi
  "${docker[@]}" rm -f "$name" >/dev/null 2>&1 || true
  "${docker[@]}" rmi "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT
printf 'FROM %s\nRUN apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv ca-certificates jq\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' "$base" |
  "${docker[@]}" build -q -t "$name" - >/dev/null
"${docker[@]}" run -d --name "$name" --privileged "$name" >/dev/null
on() { "${docker[@]}" exec "$name" "$@"; }
on_in() { "${docker[@]}" exec -i "$name" "$@"; }
boot() {
  on systemctl is-system-running --wait >/dev/null || true
  on sh -c 'for i in $(seq 90); do curl -fs http://127.0.0.1:8080/healthz >/dev/null && exit; sleep 1; done; journalctl -u constellarr --no-pager | tail -n 40; exit 1'
}
api=http://127.0.0.1:8080/api/v1
"${docker[@]}" cp "$archive" "$name:/root/$dir.tar.gz"
on systemctl is-system-running --wait >/dev/null || true
on sh -c "cd /root && tar xzf '$dir.tar.gz' && './$dir/install.sh'"
boot
on curl -fsS -c /root/session -H 'Content-Type: application/json' -d "{\"name\":\"admin\",\"password\":\"$(openssl rand -hex 24)\"}" "$api/auth/setup" >/dev/null
on curl -fsS -b /root/session "$api/operations/updates" | jq -e '.install == "native"' >/dev/null
on sh -c 'test "$(stat -c "%a %U" /var/lib/constellarr)" = "700 constellarr" &&
  test "$(stat -c "%U" /var/lib/constellarr/constellarr.db)" = "constellarr" &&
  test "$(stat -c "%U" /srv/constellarr)" = "constellarr" &&
  test "$(stat -c "%U" /opt/constellarr)" = "constellarr" &&
  test "$(stat -c "%U" /opt/constellarr/releases)" = "constellarr" &&
  test "$(stat -c "%U" /opt/constellarr/update-guard.sh)" = "constellarr" &&
  test "$(stat -c "%U" /etc/constellarr)" = "root"'
on runuser -u constellarr -- env PATH=/opt/constellarr/current/subtitle-tools/bin:/usr/bin:/bin sh -c 'par2 --version | head -n 1; ffmpeg -version | head -n 1; ffprobe -version | head -n 1; ffsubsync --version'
# The catalog comes from the bundled glibc Prowlarr worker, which needs ICU and OpenSSL from the system.
on curl -fsS --retry 60 --retry-all-errors --retry-delay 5 --max-time 50 -b /root/session "$api/torrent-sources/private-catalog" |
  jq -e 'any(.entries[]; .name == "AnimeBytes")' >/dev/null
on curl -fsS -b /root/session "$api/torrent-sources/private-catalog/animebytes" | jq -e 'any(.fields[]; .type == "password")' >/dev/null

# Save a setting before reboot and updates to prove data survives both.
on curl -fsS -b /root/session -X PUT -H 'Content-Type: application/json' -d '{"scheduleEnabled":true,"intervalHours":12,"retentionCount":5}' "$api/operations/backups/config" >/dev/null

"${docker[@]}" restart "$name" >/dev/null
boot
on curl -fsS -b /root/session "$api/auth/status" | jq -e '.authenticated and (.setupRequired == false)' >/dev/null

# Serve local release archives to test rootless in-app self-update, bad checksum refusal, and broken-binary rollback under real systemd.
arch=$(on cat "/root/$dir/ARCH")
if [ -n "$upgrade_archive" ]; then
  upgrade_dir=$(basename "$upgrade_archive" .tar.gz)
  "${docker[@]}" cp "$upgrade_archive" "$name:/root/$upgrade_dir.tar.gz"
  on sh -c "cd /root && tar xzf '$upgrade_dir.tar.gz'"
  next_ver=$(on cat "/root/$upgrade_dir/VERSION")
  next_src="/root/$upgrade_dir"
else
  next_ver="v98.0.0"
  next_src="/root/self-next"
  on sh -c "cp -R '/root/$dir' '$next_src' && echo '$next_ver' > '$next_src/VERSION'"
fi

on_in sh -eu <<EOF
mkdir -p /root/release-server/download
next_stem="constellarr-${next_ver}-linux-${arch}"
cp -R "${next_src}" "/tmp/\$next_stem"
tar -C /tmp -czf "/root/release-server/download/\${next_stem}.tar.gz" "\$next_stem"
rm -rf "/tmp/\$next_stem"
(cd /root/release-server/download && sha256sum "\${next_stem}.tar.gz" > SHA256SUMS.good)

bad_sum_ver="v98.1.0"
bad_sum_stem="constellarr-\${bad_sum_ver}-linux-${arch}"
cp "/root/release-server/download/\${next_stem}.tar.gz" "/root/release-server/download/\${bad_sum_stem}.tar.gz"
printf '0000000000000000000000000000000000000000000000000000000000000000  %s.tar.gz\n' "\$bad_sum_stem" > /root/release-server/download/SHA256SUMS.badsum

crash_ver="v98.2.0"
crash_stem="constellarr-\${crash_ver}-linux-${arch}"
cp -R "${next_src}" "/tmp/\$crash_stem"
echo "\$crash_ver" > "/tmp/\$crash_stem/VERSION"
cat > "/tmp/\$crash_stem/bin/constellarr" <<'BIN'
#!/bin/sh
if [ "\${1:-}" = "-version" ]; then echo v98.2.0; exit 0; fi
exit 1
BIN
chmod 755 "/tmp/\$crash_stem/bin/constellarr"
tar -C /tmp -czf "/root/release-server/download/\${crash_stem}.tar.gz" "\$crash_stem"
rm -rf "/tmp/\$crash_stem"
(cd /root/release-server/download && sha256sum "\${crash_stem}.tar.gz" > SHA256SUMS.crash)

cat > /root/release-server/serve.py <<'PY'
import http.server, json, os, sys
root = "/root/release-server"
class Handler(http.server.SimpleHTTPRequestHandler):
    def translate_path(self, path):
        return os.path.join(root, path.lstrip("/"))
    def log_message(self, *args):
        pass
http.server.ThreadingHTTPServer(("127.0.0.1", 18081), Handler).serve_forever()
PY

set_release() {
  ver="\$1"; stem="\$2"; sums="\$3"
  cp "/root/release-server/download/\$sums" /root/release-server/download/SHA256SUMS
  cat > /root/release-server/releases <<JSON
[{"tag_name":"\$ver","name":"Constellarr \$ver","body":"Test release \$ver","html_url":"http://127.0.0.1:18081/releases/tag/\$ver","draft":false,"prerelease":false,"published_at":"2026-12-07T00:00:00Z","assets":[{"name":"SHA256SUMS","browser_download_url":"http://127.0.0.1:18081/download/SHA256SUMS"},{"name":"\${stem}.tar.gz","browser_download_url":"http://127.0.0.1:18081/download/\${stem}.tar.gz"}]}]
JSON
}
set_release "${next_ver}" "\$next_stem" SHA256SUMS.good
nohup python3 /root/release-server/serve.py </dev/null >/dev/null 2>&1 &
for i in \$(seq 20); do curl -fsS http://127.0.0.1:18081/releases >/dev/null && break; sleep 0.2; done
echo 'CONSTELLARR_RELEASES_URL=http://127.0.0.1:18081/releases' >> /etc/constellarr/constellarr.env
systemctl restart constellarr
EOF
boot

# 1. Self-update to the newer release archive through the API (rootless under systemd).
echo "Testing rootless in-app self-update to $next_ver..."
on curl -fsS -b /root/session -X POST -H 'Content-Type: application/json' "$api/operations/updates/check" | jq -e --arg v "$next_ver" '.updateAvailable and .latest.version == $v' >/dev/null
on curl -fsS -b /root/session -X POST -H 'Content-Type: application/json' -d "{\"version\":\"$next_ver\"}" "$api/operations/updates/install" | jq -e '.installStatus.stage != null' >/dev/null
on sh -c "for i in \$(seq 120); do
  if [ \"\$(readlink /opt/constellarr/current)\" = \"releases/$next_ver\" ] && body=\$(curl -fsS -b /root/session '$api/operations/updates' 2>/dev/null) && [ -n \"\$body\" ] && printf '%s' \"\$body\" | jq -e '.installStatus.stage == \"completed\"' >/dev/null 2>&1; then
    exit 0
  fi
  sleep 1
done
journalctl -u constellarr --no-pager | tail -n 50
exit 1"
echo "Self-update to $next_ver confirmed; checking version, settings, backup, and ffsubsync..."
if [ -n "$upgrade_archive" ]; then
  on curl -fsS -b /root/session "$api/operations/updates" | jq -e --arg v "$next_ver" '.currentVersion == $v and .installStatus.stage == "completed"' >/dev/null
fi
on curl -fsS -b /root/session "$api/operations/backups/config" | jq -e '.scheduleEnabled == true and .intervalHours == 12 and .retentionCount == 5' >/dev/null
on curl -fsS -b /root/session "$api/operations/backups" | jq -e 'any(.backups[]; .origin == "rollback")' >/dev/null
on runuser -u constellarr -- /opt/constellarr/current/subtitle-tools/bin/ffsubsync --version >/dev/null

# 2. Bad checksum leaves the active release untouched and reports why.
echo "Testing bad checksum rejection..."
on_in sh -eu <<EOF
bad_sum_stem="constellarr-v98.1.0-linux-${arch}"
cp /root/release-server/download/SHA256SUMS.badsum /root/release-server/download/SHA256SUMS
cat > /root/release-server/releases <<JSON
[{"tag_name":"v98.1.0","name":"Constellarr v98.1.0","body":"Bad sum","html_url":"http://127.0.0.1:18081/releases/tag/v98.1.0","draft":false,"prerelease":false,"published_at":"2026-12-07T00:00:00Z","assets":[{"name":"SHA256SUMS","browser_download_url":"http://127.0.0.1:18081/download/SHA256SUMS"},{"name":"\${bad_sum_stem}.tar.gz","browser_download_url":"http://127.0.0.1:18081/download/\${bad_sum_stem}.tar.gz"}]}]
JSON
EOF
on curl -fsS -b /root/session -X POST -H 'Content-Type: application/json' "$api/operations/updates/check" | jq -e '.latest.version == "v98.1.0"' >/dev/null
on curl -fsS -b /root/session -X POST -H 'Content-Type: application/json' -d '{"version":"v98.1.0"}' "$api/operations/updates/install" >/dev/null
on sh -c "for i in \$(seq 30); do
  if body=\$(curl -fsS -b /root/session '$api/operations/updates' 2>/dev/null) && [ -n \"\$body\" ] && printf '%s' \"\$body\" | jq -e '.installStatus.stage == \"failed\" and (.installStatus.message | contains(\"checksum\"))' >/dev/null 2>&1; then
    exit 0
  fi
  sleep 1
done
curl -fsS -b /root/session '$api/operations/updates'
exit 1"
on sh -c "test \"\$(readlink /opt/constellarr/current)\" = 'releases/$next_ver'"

# 3. Broken binary that passes -version but crashes on startup triggers rootless rollback under real systemd.
echo "Testing automatic rootless rollback on broken binary..."
on_in sh -eu <<EOF
crash_stem="constellarr-v98.2.0-linux-${arch}"
cp /root/release-server/download/SHA256SUMS.crash /root/release-server/download/SHA256SUMS
cat > /root/release-server/releases <<JSON
[{"tag_name":"v98.2.0","name":"Constellarr v98.2.0","body":"Crash on start","html_url":"http://127.0.0.1:18081/releases/tag/v98.2.0","draft":false,"prerelease":false,"published_at":"2026-12-07T00:00:00Z","assets":[{"name":"SHA256SUMS","browser_download_url":"http://127.0.0.1:18081/download/SHA256SUMS"},{"name":"\${crash_stem}.tar.gz","browser_download_url":"http://127.0.0.1:18081/download/\${crash_stem}.tar.gz"}]}]
JSON
EOF
on curl -fsS -b /root/session -X POST -H 'Content-Type: application/json' "$api/operations/updates/check" | jq -e '.latest.version == "v98.2.0"' >/dev/null
on curl -fsS -b /root/session -X POST -H 'Content-Type: application/json' -d '{"version":"v98.2.0"}' "$api/operations/updates/install" >/dev/null
on sh -c "for i in \$(seq 120); do
  if [ \"\$(readlink /opt/constellarr/current)\" = \"releases/$next_ver\" ] && body=\$(curl -fsS -b /root/session '$api/operations/updates' 2>/dev/null) && [ -n \"\$body\" ] && printf '%s' \"\$body\" | jq -e '.installStatus.stage == \"failed\" and (.installStatus.message | contains(\"rolled back\"))' >/dev/null 2>&1; then
    exit 0
  fi
  sleep 1
done
journalctl -u constellarr --no-pager | tail -n 50
exit 1"
echo "Automatic rollback verified; checking preserved settings and manual install.sh..."
on curl -fsS -b /root/session "$api/operations/backups/config" | jq -e '.scheduleEnabled == true and .intervalHours == 12 and .retentionCount == 5' >/dev/null

# Remove test release URL override, then verify manual install.sh reinstall and upgrade still work.
on sed -i '/^CONSTELLARR_RELEASES_URL=/d' /etc/constellarr/constellarr.env
on "/root/$dir/install.sh"
on sh -c "cp -R '/root/$dir' /root/next && echo v99.0.0 > /root/next/VERSION && /root/next/install.sh"
boot
on curl -fsS -b /root/session "$api/auth/status" | jq -e '.authenticated' >/dev/null
on sh -c 'test "$(readlink /opt/constellarr/current)" = releases/v99.0.0 && test "$(ls -1 /opt/constellarr/releases | wc -l)" -eq 2'
echo "The native install, its helpers, a reboot, in-app self-update, rollback, reinstall and manual upgrade passed on $base."
