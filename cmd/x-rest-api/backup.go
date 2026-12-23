package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"time"

	"x-rest-api/internal/config"
	"x-rest-api/internal/store"
)

const usage = `usage:
  x-rest-api                  run the server
  x-rest-api backup <file>    copy the database at DB_PATH to a new file
  x-rest-api restore <file>   replace the database at DB_PATH with a backup; stop the server first`

// command runs what the arguments name: the server without any, or one backup
// or restore of the database at DB_PATH, whose result it reports to out.
func command(args []string, out io.Writer) error {
	if len(args) == 0 {
		return run()
	}
	if len(args) != 2 {
		return errors.New(usage)
	}
	db, file := config.Load().DBPath, args[1]
	switch args[0] {
	case "backup":
		return backupTo(db, file, out)
	case "restore":
		return restoreFrom(db, file, out)
	}
	return errors.New(usage)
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
			log.Printf("daily backup: %v", err)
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
		log.Printf("daily backup written to %s", path)
	}
	return err
}
