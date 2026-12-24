package main

import (
	"errors"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"x-rest-api/internal/store"
	"x-rest-api/internal/version"
)

// startServer runs the program without arguments on a free port with the
// database at db, and returns its address and the channel that gets its result.
func startServer(t *testing.T, db string) (string, <-chan error) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("release the port: %v", err)
	}
	return addr, startServerOn(t, addr, db)
}

// startServerOn is startServer on the port of addr.
func startServerOn(t *testing.T, addr, db string) <-chan error {
	t.Helper()
	t.Setenv("PORT", addr[strings.LastIndex(addr, ":")+1:])
	t.Setenv("DB_PATH", db)
	restoreLog(t)
	done := make(chan error, 1)
	go func() { done <- command(nil, io.Discard) }()
	return done
}

// restoreLog puts the process-wide log back at the end of the test, because the
// server sets it up for itself.
func restoreLog(t *testing.T) {
	t.Helper()
	logger, out, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		slog.SetLogLoggerLevel(slog.LevelInfo)
		log.SetOutput(out)
		log.SetFlags(flags)
	})
}

// TestServerNeedsItsPort checks a port another program holds ends the program
// with an error, after it closed the database: no write-ahead log stays.
func TestServerNeedsItsPort(t *testing.T) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() {
		if err := l.Close(); err != nil {
			t.Errorf("release the port: %v", err)
		}
	}()
	db := filepath.Join(t.TempDir(), "t.db")
	disableBackup(t, db)
	done := startServerOn(t, l.Addr().String(), db)
	if err := receive(t, done, "the server runs without its port"); !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("the server ended with %v, want the port in use", err)
	}
	if _, err := os.Stat(db + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("write-ahead log after the stop: %v, want none", err)
	}
}

// getHealth reads /health once the server at addr answers.
func getHealth(t *testing.T, addr string, done <-chan error) string {
	t.Helper()
	client := http.Client{Timeout: time.Second}
	for range 200 {
		resp, err := client.Get("http://" + addr + "/health")
		if err == nil {
			body, err := io.ReadAll(resp.Body)
			if err := errors.Join(err, resp.Body.Close()); err != nil {
				t.Fatalf("read /health: %v", err)
			}
			return resp.Status + " " + string(body)
		}
		select {
		case err := <-done:
			t.Fatalf("the server stopped before it answered: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatal("the server did not answer within 10 seconds")
	return ""
}

// terminate sends this process SIGTERM until the server stops, and returns its
// result. The signal repeats because the server may answer a moment before it
// listens for signals.
func terminate(t *testing.T, done <-chan error) error {
	t.Helper()
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatalf("FindProcess: %v", err)
	}
	for range 200 {
		if err := self.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		select {
		case err := <-done:
			return err
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatal("the server did not stop within 10 seconds of SIGTERM")
	return nil
}

// TestServerRunsUntilSIGTERM starts the whole program on an empty database,
// reads /health without a key, and stops it the way Docker does. An idle server
// stops without an error, frees its port and closes the database, which leaves
// no write-ahead log beside the file.
func TestServerRunsUntilSIGTERM(t *testing.T) {
	// SIGTERM ends a process nobody handles it in, so the test takes it too.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, syscall.SIGTERM)
	defer signal.Stop(guard)
	db := filepath.Join(t.TempDir(), "t.db")
	disableBackup(t, db)

	addr, done := startServer(t, db)
	health := getHealth(t, addr, done)
	if !strings.HasPrefix(health, "200 OK ") || !strings.Contains(health, `"status":"ok"`) || !strings.Contains(health, version.Version) {
		t.Errorf("/health = %s, want 200, status ok and version %s", health, version.Version)
	}
	if err := terminate(t, done); err != nil {
		t.Errorf("stopping an idle server returned %v", err)
	}
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		t.Errorf("the stopped server still listens (close: %v)", conn.Close())
	}
	if _, err := os.Stat(db + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("write-ahead log after the stop: %v, want none", err)
	}
}

// disableBackup turns the daily backup off in the database at path, so no copy
// is written while the test removes its directory.
func disableBackup(t *testing.T, path string) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := errors.Join(st.SetSetting(store.SettingBackupKeep, "0"), st.Close()); err != nil {
		t.Fatalf("turn the backup off: %v", err)
	}
}

// TestServerNeedsItsDatabase checks a database that cannot be opened ends the
// program with an error instead of serving without one.
func TestServerNeedsItsDatabase(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, done := startServer(t, filepath.Join(file, "t.db"))
	select {
	case err := <-done:
		if err == nil {
			t.Error("the server ended without an error")
		}
	case <-time.After(10 * time.Second):
		t.Error("the server runs without its database")
	}
}
