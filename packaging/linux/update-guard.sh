#!/bin/sh
# Rolls back an unconfirmed self-update if the new Constellarr release fails before becoming ready.
set -eu

app=${CONSTELLARR_APP_DIR:-/opt/constellarr}
pending="$app/.pending-update"
handoff="$app/.update-handoff"

[ -f "$pending" ] || exit 0

# The previous release exits with status 75 right after swapping the symlink; consume the handoff once and let systemd start the new release.
if [ -f "$handoff" ]; then
	rm -f "$handoff"
	if [ "${EXIT_CODE:-}" = "exited" ] && [ "${EXIT_STATUS:-}" = "75" ]; then
		exit 0
	fi
fi

previous=""
target=""
from_version=""
target_version=""
backup_id=""
while IFS='=' read -r key value; do
	case "$key" in
		previous) previous=$value ;;
		target) target=$value ;;
		from_version) from_version=$value ;;
		target_version) target_version=$value ;;
		backup_id) backup_id=$value ;;
	esac
done < "$pending"

valid_rel() {
	case "$1" in
		releases/*)
			case "$1" in *..*|releases/*/*) return 1 ;; esac
			return 0 ;;
		*) return 1 ;;
	esac
}

if valid_rel "$previous" && [ -d "$app/$previous" ]; then
	ln -sfn "$previous" "$app/current.new"
	mv -T "$app/current.new" "$app/current"
fi

if valid_rel "$target" && [ "$target" != "$previous" ] && [ -d "$app/$target" ]; then
	rm -rf "$app/$target"
fi

now=$(date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo "")
tmp="$app/.last-update-error.tmp.$$"
cat > "$tmp" <<EOF
target_version=$target_version
from_version=$from_version
backup_id=$backup_id
exit_code=${EXIT_CODE:-}
exit_status=${EXIT_STATUS:-}
service_result=${SERVICE_RESULT:-}
occurred_at=$now
EOF
mv -f "$tmp" "$app/.last-update-error"
rm -f "$pending" "$handoff"

# Force Restart=on-failure if a broken new binary exited 0 without confirming startup.
if [ "${SERVICE_RESULT:-}" = "success" ]; then
	exit 1
fi
exit 0
