package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestHealthcheckFollowsTheServer checks the command succeeds while the real
// server runs and fails once it has stopped, which is what Docker reads.
func TestHealthcheckFollowsTheServer(t *testing.T) {
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, syscall.SIGTERM)
	defer signal.Stop(guard)
	db := filepath.Join(t.TempDir(), "t.db")
	disableBackup(t, db)

	addr, done := startServer(t, db)
	getHealth(t, addr, done)
	if err := command([]string{"healthcheck"}, io.Discard); err != nil {
		t.Errorf("healthcheck of a running server: %v", err)
	}
	if err := terminate(t, done); err != nil {
		t.Errorf("stop: %v", err)
	}
	if err := command([]string{"healthcheck"}, io.Discard); err == nil {
		t.Error("healthcheck of a stopped server succeeded")
	}
}

// TestHealthcheckFailsWhenNotReady checks a server that answers but is not ready
// fails the command, and that the command asks /ready.
func TestHealthcheckFailsWhenNotReady(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("address: %v", err)
	}
	t.Setenv("PORT", port)
	if err := command([]string{"healthcheck"}, io.Discard); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("err = %v, want the 503", err)
	}
	if asked != "/ready" {
		t.Errorf("asked %q, want /ready", asked)
	}
}
