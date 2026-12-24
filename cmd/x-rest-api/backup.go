package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"x-rest-api/internal/config"
	"x-rest-api/internal/logging"
	"x-rest-api/internal/store"
)

const usage = `usage:
  x-rest-api                  run the server
  x-rest-api backup <file>    copy the database at DB_PATH to a new file
  x-rest-api restore <file>   replace the database at DB_PATH with a backup; stop the server first
  x-rest-api reset-admin      remove the admin from the database at DB_PATH, to set up a new one
  x-rest-api healthcheck      ask the server on PORT whether it is ready`

// command runs what the arguments name: the server without any, one backup,
// restore or admin reset of the database at DB_PATH, whose result it reports to
// out, or a check of the running server.
func command(args []string, out io.Writer) error {
	if len(args) == 0 {
		return run()
	}
	cfg := config.Load()
	db := cfg.DBPath
	switch {
	case len(args) == 1 && args[0] == "healthcheck":
		return healthcheck(cfg.Addr)
	case len(args) == 1 && args[0] == "reset-admin":
		return resetAdmin(db, out)
	case len(args) == 2 && args[0] == "backup":
		return backupTo(db, args[1], out)
	case len(args) == 2 && args[0] == "restore":
		return restoreFrom(db, args[1], out)
	}
	return errors.New(usage)
}

// resetAdmin removes the admin. The setup code lives in the server's memory, so
// only the server can show it.
func resetAdmin(db string, out io.Writer) error {
	if err := store.ResetAdmin(db); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "removed the admin from %s\nopen /admin/setup, then copy the setup code from the server log\n", db)
	return err
}

func backupTo(db, file string, out io.Writer) error {
	if err := store.Backup(db, file); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "backed up %s to %s\n", db, file)
	return err
}

func restoreFrom(db, file string, out io.Writer) error {
	aside, err := store.Restore(db, file, time.Now())
	if err != nil {
		return err
	}
	if aside != "" {
		if _, err := fmt.Fprintf(out, "kept the previous database as %s\n", aside); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "restored %s from %s\n", db, file)
	return err
}

// backupLoop takes the daily backup when one is due: at startup, then on an
// hourly check.
func backupLoop(ctx context.Context, st *store.Store, dbPath string) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := dailyBackup(st, dbPath); err != nil {
			logging.Errorf(ctx, "daily backup: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// dailyBackup takes the daily backup if one is due and the setting allows it.
func dailyBackup(st *store.Store, dbPath string) error {
	keep, err := st.BackupKeep()
	if err != nil {
		return err
	}
	path, err := store.BackupDaily(dbPath, keep, time.Now())
	if path != "" {
		logging.Infof(context.Background(), "daily backup written to %s", path)
	}
	return err
}
