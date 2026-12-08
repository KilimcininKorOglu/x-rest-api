package server

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// brokenWriter is a ResponseWriter whose body write fails, as when the client
// hangs up mid-response.
type brokenWriter struct{ header http.Header }

func (b *brokenWriter) Header() http.Header       { return b.header }
func (b *brokenWriter) WriteHeader(int)           {}
func (b *brokenWriter) Write([]byte) (int, error) { return 0, errors.New("client gone") }

// TestWriteCSVLogsWriteError checks a CSV body the client never receives is
// logged instead of dropped.
func TestWriteCSVLogsWriteError(t *testing.T) {
	type row struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	buf := captureLog(t)
	if !writeCSV(&brokenWriter{header: http.Header{}}, []row{{ID: "1", Text: "hello"}}, "") {
		t.Fatal("writeCSV returned false for a slice of structs")
	}
	if !strings.Contains(buf.String(), "write csv") || !strings.Contains(buf.String(), "client gone") {
		t.Errorf("log = %q, want the failed csv write", buf.String())
	}
}
