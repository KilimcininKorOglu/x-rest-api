# Backup and restore

One SQLite file holds everything: account cookies, API keys, the admin user, settings, saved feeds and logs. If you lose it, you must add every account again, and every feed address changes.

::: warning
A backup holds plaintext cookies and API keys, like the database. Store it as you store a password.
:::

## Daily backups

The server copies the database once a day into the `backups` directory beside it, for example `data/backups/x-rest-api-20260101-100000.db`. The time in the name is UTC. It keeps the newest 7 copies and deletes older ones. Files with other names are never deleted.

Change the number with **Daily backups to keep** in Settings. `0` turns the daily backups off. A failed backup is written to the server log, and the older copies stay.

These copies are on the same disk as the database. They help after a damaged database or a wrong delete, not after a lost disk. Copy the directory to another machine as well, for example from a daily cron job on that machine:

```bash
rsync -a server:/path/to/x-rest-api/data/backups/ ./x-rest-api-backups/
```

## Take a backup now

The command works while the server runs. It does not overwrite an existing file.

With Docker:

```bash
docker compose exec api /app/x-rest-api backup /app/data/backups/manual.db
```

With the binary, using the same `DB_PATH` as the server:

```bash
./bin/x-rest-api backup data/backups/manual.db
```

## Restore a backup

Stop the server first. The command refuses to run while a server has the database open.

With Docker:

```bash
docker compose stop api
docker compose run --rm api restore /app/data/backups/x-rest-api-20260101-100000.db
docker compose up -d api
```

With the binary:

```bash
./bin/x-rest-api restore data/backups/x-rest-api-20260101-100000.db
```

The command checks the backup before it changes anything, and refuses a damaged file or a file that is not an x-rest-api database. It renames the current database to `x-rest-api.db.before-restore-` plus the time, and prints that name. Delete that file when you no longer need it.

Do not restore by copying the file over the database. SQLite would apply the old `x-rest-api.db-wal` file to the restored database and damage it.

## What you can lose

With the daily backups on, a restore loses at most the changes of about one day. After a restore, check four things:

- The accounts on **Accounts** still work. Use **Test cookies**, because x.com may have ended a session since the backup.
- API keys you deleted after the backup are back. Delete them again.
- Changes in Settings after the backup are gone.
- The admin password is the one of the backup. If you changed it later because it leaked, change it again.
