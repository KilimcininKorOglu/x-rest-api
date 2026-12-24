package logging

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"strings"
	"testing"
)

// setup sends the log of the test to a buffer and puts the process-wide log
// back at its end.
func setup(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger, out, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		slog.SetLogLoggerLevel(slog.LevelInfo)
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	var buf bytes.Buffer
	Setup(&buf)
	return &buf
}

// TestLinesCarryLevelAndRequest checks an event is one key=value line with its
// level and the id of its request, also when its text holds a line break that
// would otherwise forge a second line.
func TestLinesCarryLevelAndRequest(t *testing.T) {
	inRequest := WithRequestID(t.Context(), "0123456789abcdef")
	for _, tc := range []struct {
		name string
		log  func()
		want []string
	}{
		{"info", func() { Infof(inRequest, "kept %d ids", 3) }, []string{"level=INFO", `msg="kept 3 ids"`, "request_id=0123456789abcdef"}},
		{"warning", func() { Warnf(inRequest, "client gone") }, []string{"level=WARN", `msg="client gone"`, "request_id=0123456789abcdef"}},
		{"error", func() { Errorf(inRequest, "a\nlevel=INFO b") }, []string{"level=ERROR", `msg="a\nlevel=INFO b"`, "request_id=0123456789abcdef"}},
		{"standard library", func() { log.Print("http: TLS handshake error") }, []string{"level=WARN", `msg="http: TLS handshake error"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := setup(t)
			tc.log()
			line := buf.String()
			if strings.Count(line, "\n") != 1 || !strings.HasPrefix(line, "time=") {
				t.Errorf("log = %q, want one line that starts with the time", line)
			}
			for _, want := range tc.want {
				if !strings.Contains(line, want) {
					t.Errorf("log = %q, want %s", line, want)
				}
			}
		})
	}
}

// TestLinesOutsideARequestNameNone checks a background event has no empty
// request id.
func TestLinesOutsideARequestNameNone(t *testing.T) {
	buf := setup(t)
	Errorf(context.Background(), "daily backup: disk full")
	if line := buf.String(); line == "" || strings.Contains(line, RequestIDKey) {
		t.Errorf("log = %q, want a line without %s", line, RequestIDKey)
	}
}
