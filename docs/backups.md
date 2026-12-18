---
description: Scheduled backups of the Croncrow database, downloading one, and how to restore the server from a backup.
---

# Backups and restore

Everything Croncrow knows is in one SQLite database, `croncrow.db`, in the
data folder (`/data` in the Docker image). The server backs it up on its own.

## Scheduled backups

By default the server makes a backup **every 24 hours** and keeps the **3**
newest ones, in `<data folder>/backups/`:

```txt
/data/backups/croncrow-20261218-030000.db
```

Each backup is a complete, consistent copy of the live database, made with
SQLite's `VACUUM INTO` while the server keeps running. Files are readable by
the server's user only (mode `0600`).

Change the schedule in **Settings → Backups**, or with
`CRONCROW_BACKUP_INTERVAL_HOURS` (`0` turns scheduled backups off, up to 168)
and `CRONCROW_BACKUP_KEEP` (1 to 100). The same page shows the latest backup,
the next one, and says so when the latest attempt failed (the details are in
the server's log); a failed backup is tried again an hour later.

::: warning Backups hold every secret
A backup contains everything: password hashes, notification channel settings
(webhook URLs, tokens), agent key hashes, run output. Keep copies as safe as
the data folder itself.
:::

Backups live next to the database: they protect against mistakes and a broken
database, not against losing the disk. Copy them elsewhere too, for example
with your usual backup tool on `<data folder>/backups/`.

## Downloading a backup

Admins can make a backup at once (**Back up now**) and download any of them
from **Settings → Backups**. The download is streamed and recorded in the
[audit log](./audit-log.md). Viewers and API tokens cannot list or download
backups.

## Restoring

1. **Stop the server**, so that nothing writes to the database meanwhile:

   ```sh
   docker compose stop croncrow
   ```

2. **Keep the current database aside**, in case you need it again. Move the
   write-ahead log files with it:

   ```sh
   cd /path/to/data
   mkdir -p before-restore
   mv croncrow.db croncrow.db-wal croncrow.db-shm before-restore/ 2>/dev/null
   ```

3. **Put the backup in place** under the database's name, owned by the
   server's user:

   ```sh
   cp backups/croncrow-20261218-030000.db croncrow.db
   chmod 600 croncrow.db
   # Docker image: the server runs as uid 10001
   chown 10001:10001 croncrow.db
   ```

   A downloaded backup is restored the same way: copy the file you saved to
   `croncrow.db`.

4. **Start the server** again:

   ```sh
   docker compose start croncrow
   ```

   A backup made by an older version is upgraded at startup, like any
   database.

Agents keep working: their keys are in the backup. Runs that happened after
the backup was made and that the agents had already sent are lost; runs still
in an agent's spool are sent again.

To check a backup without restoring it, open it with `sqlite3`:

```sh
sqlite3 backups/croncrow-20261218-030000.db "PRAGMA integrity_check; SELECT COUNT(*) FROM jobs;"
```
