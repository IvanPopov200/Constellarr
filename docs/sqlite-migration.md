# Moving from PostgreSQL to SQLite

Constellarr now stores everything in one SQLite file (`DATABASE_PATH`, by default
`/config/constellarr.db` in Compose). Installations that ran on PostgreSQL convert once,
offline, with `constellarr-migrate`. The converter only reads PostgreSQL, so the old
database stays intact as your way back.

Media, downloads, the data directory, and the private tracker worker's files are not
touched by the conversion; only database rows move.

## What the converter does

1. Refuses to start when the target file, or a `-wal`, `-shm`, or `-journal` file beside
   it, already exists. Nothing is ever overwritten.
2. Opens one read-only, repeatable-read transaction on PostgreSQL, so every table is
   read from the same snapshot. It requires schema version 33, the last PostgreSQL
   release's schema.
3. Builds the SQLite schema with the application's own migrations in a temporary file
   next to the target (`<target>.partial-<random>`), replaces the baseline's seed rows,
   and copies every table in one SQLite transaction. JSON and arrays become JSON text,
   booleans become 0/1, timestamps become UTC text, and identity counters continue after
   the highest PostgreSQL id ever issued, including ids of deleted rows.
4. Refuses to finish when PostgreSQL has a table or column the SQLite schema does not,
   when any row count differs, or when `PRAGMA foreign_key_check` or
   `PRAGMA integrity_check` reports a problem.
5. Publishes the finished file under the target name with a hard link, which also fails
   instead of replacing a file created in the meantime.

On any failure the temporary file is removed, no target file appears, and PostgreSQL is
unchanged, so you can fix the cause and run it again. Connection errors are reported
without hosts, users, or passwords.

## Converting a Compose installation

1. While still on the PostgreSQL release, update to its latest version and start it once
   so its migrations reach version 33. Create a backup from **Settings → Backups** as an
   extra safety copy.
2. Stop the application but leave PostgreSQL running:

   ```sh
   docker compose stop app
   ```

3. Keep a private copy of the old `.env` (`cp -p .env .env.postgres && chmod 600 .env.postgres`).
   Update to the SQLite release and build the image with `docker compose build`. Keep
   the old connection settings in place until the converter finishes.
4. Create the configuration directory as the user the container runs as
   (`APP_UID`, 1000 by default):

   ```sh
   mkdir -m 700 config
   ```

5. Convert into it. `compose run` joins the project network, where the old container
   still answers as `postgres`. Use the user and database name from `.env.postgres`. The
   password travels in `PGPASSWORD`, never in the URL or the command line, so special
   characters need no escaping:

   ```sh
   read -rs PGPASSWORD && export PGPASSWORD
   docker compose run --rm --no-deps --entrypoint constellarr-migrate \
     -e PGPASSWORD \
     -e SOURCE_DATABASE_URL="postgresql://constellarr@postgres:5432/constellarr?sslmode=disable" \
     app -to /config/constellarr.db
   unset PGPASSWORD
   ```

   The command prints one line per table and a total, and ends with
   `PostgreSQL was not changed.`
6. After conversion succeeds, remove `DATABASE_URL` and `POSTGRES_PASSWORD` from
   the active `.env`. Start the new release with `docker compose up -d --wait` and
   check your library, queue, and settings.

The old PostgreSQL container and its `constellarr_postgres_data` volume stay as they
are, which keeps the way back open. Once you are satisfied, you may stop the container
with `docker stop constellarr-postgres-1`; remove it and the volume only when you no
longer want to roll back.

If the old PostgreSQL container is already gone, start a temporary one on the old volume
and point the converter at it:

```sh
docker run -d --name constellarr-legacy-pg --network constellarr_default \
  -v constellarr_postgres_data:/var/lib/postgresql postgres:18.6-alpine
read -rs PGPASSWORD && export PGPASSWORD
docker compose run --rm --no-deps --entrypoint constellarr-migrate -e PGPASSWORD \
  -e SOURCE_DATABASE_URL="postgresql://constellarr@constellarr-legacy-pg:5432/constellarr?sslmode=disable" \
  app -to /config/constellarr.db
unset PGPASSWORD
docker stop constellarr-legacy-pg
```

## Native installations

Build the converter with `go -C backend build -o ../bin/constellarr-migrate ./cmd/constellarr-migrate`,
stop Constellarr, and run:

```sh
read -rs PGPASSWORD && export PGPASSWORD
SOURCE_DATABASE_URL='postgresql://constellarr@127.0.0.1:5432/constellarr' \
  ./bin/constellarr-migrate -to "$DATABASE_PATH"
unset PGPASSWORD
```

`-to` defaults to `DATABASE_PATH`, and the source falls back to `DATABASE_URL`. The
source is read from the environment, never from arguments, and the standard `PG*`
variables such as `PGPASSWORD` apply, so the password stays out of process listings.

## Converting a backup made by a PostgreSQL release

Backups from the PostgreSQL releases (backup format version 1) contain a custom-format
`pg_dump`. The SQLite release still lists and downloads them, but cannot import or
restore them. Load the dump into a temporary PostgreSQL server and convert that:

```sh
mkdir legacy-backup && tar -xf constellarr-backup-<id>.tar -C legacy-backup
docker run -d --name constellarr-restore-pg -e POSTGRES_USER=constellarr \
  -e POSTGRES_PASSWORD=temporary -e POSTGRES_DB=constellarr \
  -p 127.0.0.1:55432:5432 postgres:18.6-alpine
docker exec -i constellarr-restore-pg pg_restore -U constellarr -d constellarr \
  --no-owner --no-privileges --exit-on-error < legacy-backup/database.dump
PGPASSWORD=temporary SOURCE_DATABASE_URL='postgresql://constellarr@127.0.0.1:55432/constellarr?sslmode=disable' \
  ./bin/constellarr-migrate -to ./restored.db
docker rm -f constellarr-restore-pg
```

Wait until `pg_isready` succeeds inside the container before running `pg_restore`. If
the backup came from an older release and the converter reports a schema version below
33, start the last PostgreSQL release of Constellarr once against the temporary database
so it applies its migrations, stop it, and run the converter again.

To use the result, stop Constellarr, move the current database file and its `-wal` and
`-shm` files aside, put `restored.db` at `DATABASE_PATH`, and start Constellarr.
`legacy-backup/files.tar` holds the configuration files the old release kept in its data
directory (`DOWNLOAD_DIR`, `/data` in Compose), not in `/config`; copy any you need back
into the data directory by hand.

## Rolling back

PostgreSQL is never written to, so going back is: stop the SQLite release, check out the
last PostgreSQL release, restore `.env.postgres` as `.env`, and start it; it uses the
untouched `constellarr_postgres_data` volume. Changes made after switching to SQLite, such as new
downloads, requests, or settings, exist only in the SQLite file and are not carried back.

## Testing

`go test ./cmd/constellarr-migrate` runs the converter against a disposable PostgreSQL
database built from the pinned pre-SQLite migrations in
`backend/cmd/constellarr-migrate/testdata/postgres` when `TEST_LEGACY_DATABASE_URL`
points at a server where the test user may create databases. Without it, only the
checks that need no PostgreSQL run.
