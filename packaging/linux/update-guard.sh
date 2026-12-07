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
db_path=""
backup_path=""
schema_version=""
while IFS='=' read -r key value; do
	case "$key" in
		previous) previous=$value ;;
		target) target=$value ;;
		from_version) from_version=$value ;;
		target_version) target_version=$value ;;
		backup_id) backup_id=$value ;;
		db_path) db_path=$value ;;
		backup_path) backup_path=$value ;;
		schema_version) schema_version=$value ;;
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

# Restore the pre-update SQLite database offline if the failed startup migrated or damaged its schema.
db_restored="false"
db_restore_error=""
if [ -n "$db_path" ] && [ -n "$backup_path" ] && [ -n "$schema_version" ] && [ -e "$db_path" ]; then
	if restore_out=$(python3 - "$db_path" "$backup_path" "$schema_version" 2>&1 <<'PY'
import hashlib, json, os, shutil, sqlite3, sys, tarfile, tempfile, zipfile

db_path, backup_path, expected_raw = sys.argv[1], sys.argv[2], sys.argv[3]
try:
    expected = int(expected_raw)
except ValueError:
    print("unchanged")
    sys.exit(0)
if expected <= 0:
    print("unchanged")
    sys.exit(0)

needs_restore = False
try:
    conn = sqlite3.connect(db_path)
    try:
        cur = conn.cursor()
        cur.execute("SELECT coalesce(max(version), 0) FROM schema_migrations")
        mig_ver = int(cur.fetchone()[0] or 0)
        cur.execute("PRAGMA user_version")
        user_ver = int(cur.fetchone()[0] or 0)
        if mig_ver > expected or (user_ver > 0 and user_ver > expected):
            needs_restore = True
    finally:
        conn.close()
except Exception:
    needs_restore = True

if not needs_restore:
    print("unchanged")
    sys.exit(0)

db_dir = os.path.dirname(os.path.abspath(db_path))
fd, tmp_path = tempfile.mkstemp(prefix=".rollback-db-", dir=db_dir)
try:
    os.chmod(tmp_path, 0o600)
    expected_sha = ""
    if os.path.isdir(backup_path):
        src_db = os.path.join(backup_path, "database.dump")
        manifest_path = os.path.join(backup_path, "manifest.json")
        if os.path.isfile(manifest_path):
            with open(manifest_path, "r", encoding="utf-8") as mf:
                expected_sha = str(json.load(mf).get("databaseSha256", "")).lower()
        with open(src_db, "rb") as src, os.fdopen(fd, "wb") as dst:
            fd = -1
            shutil.copyfileobj(src, dst)
            dst.flush()
            os.fsync(dst.fileno())
    elif zipfile.is_zipfile(backup_path):
        with zipfile.ZipFile(backup_path, "r") as zf:
            if "manifest.json" in zf.namelist():
                expected_sha = str(json.loads(zf.read("manifest.json")).get("databaseSha256", "")).lower()
            with zf.open("database.dump", "r") as src, os.fdopen(fd, "wb") as dst:
                fd = -1
                shutil.copyfileobj(src, dst)
                dst.flush()
                os.fsync(dst.fileno())
    elif tarfile.is_tarfile(backup_path):
        with tarfile.open(backup_path, "r:*") as tf:
            try:
                mf = tf.extractfile("manifest.json")
                if mf is not None:
                    expected_sha = str(json.loads(mf.read()).get("databaseSha256", "")).lower()
            except KeyError:
                pass
            src = tf.extractfile("database.dump")
            if src is None:
                raise RuntimeError("backup archive missing database.dump")
            with src, os.fdopen(fd, "wb") as dst:
                fd = -1
                shutil.copyfileobj(src, dst)
                dst.flush()
                os.fsync(dst.fileno())
    else:
        manifest_path = os.path.join(os.path.dirname(backup_path), "manifest.json")
        if os.path.isfile(manifest_path):
            with open(manifest_path, "r", encoding="utf-8") as mf:
                expected_sha = str(json.load(mf).get("databaseSha256", "")).lower()
        with open(backup_path, "rb") as src, os.fdopen(fd, "wb") as dst:
            fd = -1
            shutil.copyfileobj(src, dst)
            dst.flush()
            os.fsync(dst.fileno())

    if expected_sha:
        h = hashlib.sha256()
        with open(tmp_path, "rb") as check_f:
            for chunk in iter(lambda: check_f.read(65536), b""):
                h.update(chunk)
        if h.hexdigest().lower() != expected_sha:
            raise RuntimeError("backup database checksum mismatch")

    check_conn = sqlite3.connect(tmp_path)
    try:
        res = check_conn.execute("PRAGMA integrity_check(1)").fetchone()
        if not res or res[0] != "ok":
            raise RuntimeError("backup database failed integrity check")
    finally:
        check_conn.close()

    for suffix in ("-wal", "-shm", "-journal"):
        try:
            os.unlink(db_path + suffix)
        except FileNotFoundError:
            pass
    os.replace(tmp_path, db_path)
    for suffix in ("-wal", "-shm"):
        try:
            os.unlink(db_path + suffix)
        except FileNotFoundError:
            pass
    dir_fd = os.open(db_dir, os.O_RDONLY)
    try:
        os.fsync(dir_fd)
    finally:
        os.close(dir_fd)
    print("restored")
except Exception as exc:
    if fd >= 0:
        os.close(fd)
    try:
        os.unlink(tmp_path)
    except OSError:
        pass
    print(f"error:{exc}", file=sys.stderr)
    sys.exit(1)
PY
	); then
		if [ "$restore_out" = "restored" ]; then
			db_restored="true"
		fi
	else
		db_restore_error=$(printf '%s' "$restore_out" | tr '\r\n' '  ' | sed 's/^error://')
	fi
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
db_restored=$db_restored
db_restore_error=$db_restore_error
occurred_at=$now
EOF
mv -f "$tmp" "$app/.last-update-error"
rm -f "$pending" "$handoff"

# Force Restart=on-failure if a broken new binary exited 0 without confirming startup.
if [ "${SERVICE_RESULT:-}" = "success" ]; then
	exit 1
fi
exit 0
