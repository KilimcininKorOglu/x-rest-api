package server

import (
	"bytes"
	"database/sql"
	"net/http"
	"strings"
	"testing"
)

// lineWith returns the one line of out that holds text.
func lineWith(t *testing.T, out, text string) string {
	t.Helper()
	var found []string
	for line := range strings.Lines(out) {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("log has %d lines with %q, want 1:\n%s", len(found), text, out)
	}
	return found[0]
}

// wantFields checks a log line holds every field.
func wantFields(t *testing.T, line string, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if !strings.Contains(line, field) {
			t.Errorf("log line %q lacks %s", line, field)
		}
	}
}

// accessLogTo sends the access log of g to a buffer and mounts panel at /admin.
func accessLogTo(t *testing.T, g *metricsRig, panel http.Handler) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	g.s.accessLog = &buf
	h, err := g.s.Routes(panel)
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	g.h = h
	return &buf
}

// TestFailureLineNamesItsRequest checks the log line of a failed key lookup
// holds the X-Request-Id of the reply, so a caller's report leads to the cause.
func TestFailureLineNamesItsRequest(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	if err := g.s.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	out := captureLog(t)
	w := g.send(http.MethodGet, "/v1/users/12/tweets", "Bearer k-any")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", w.Code)
	}
	wantFields(t, lineWith(t, out.String(), "database is closed"), "ERROR", "request_id="+w.Header().Get("X-Request-Id"))
}

// TestLockFailureLineNamesItsRequest checks the same for a line the pool writes
// deep inside a read: the lock of a rate-limited account that cannot be saved.
func TestLockFailureLineNamesItsRequest(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	db, err := sql.Open("sqlite", g.dbPath)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if _, err := db.Exec(`CREATE TRIGGER refuse_locks BEFORE INSERT ON account_locks BEGIN SELECT RAISE(ABORT, 'locks refused'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	out := captureLog(t)
	w := g.send(http.MethodGet, "/v1/users/12/tweets", "Bearer k-any")
	id := w.Header().Get("X-Request-Id")
	if id == "" || !strings.Contains(out.String(), "locks refused") {
		t.Fatalf("status %d, id %q, log %q, want a failed lock", w.Code, id, out.String())
	}
	for line := range strings.Lines(out.String()) {
		if strings.Contains(line, "locks refused") {
			wantFields(t, line, "ERROR", "request_id="+id)
		}
	}
}

// TestAccessLogLine checks a request is one key=value line that carries what an
// operator filters by, and that a 5xx stands out by its level.
func TestAccessLogLine(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	out := accessLogTo(t, g, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	w := g.send(http.MethodGet, "/health", "")
	wantFields(t, lineWith(t, out.String(), "uri=/health"), "level=INFO", "msg=request", "method=GET", "status=200",
		"remote_ip=192.0.2.1", "request_id="+w.Header().Get("X-Request-Id"), "duration_ms=")
	w = g.send(http.MethodGet, "/admin/broken", "")
	wantFields(t, lineWith(t, out.String(), "uri=/admin/broken"), "level=ERROR", "status=502", "request_id="+w.Header().Get("X-Request-Id"))
}

// TestPanicIsLoggedWithItsRequest checks a handler that panics answers 500 and
// leaves its cause and stack in one line of the log that names the request.
func TestPanicIsLoggedWithItsRequest(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	out := accessLogTo(t, g, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("broken panel page")
	}))
	w := g.send(http.MethodGet, "/admin/broken", "")
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", w.Code)
	}
	wantFields(t, lineWith(t, out.String(), "broken panel page"), "level=ERROR", "server_log_test.go", "request_id="+w.Header().Get("X-Request-Id"))
	wantFields(t, lineWith(t, out.String(), "msg=request"), "level=ERROR", "status=500")
}
