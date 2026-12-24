package admin

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("client gone") }

// TestSendPageLogsWriteError checks a rendered page the browser never receives
// is logged with the page name instead of dropped.
func TestSendPageLogsWriteError(t *testing.T) {
	var logBuf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	sendPage(t.Context(), failingWriter{}, bytes.NewBufferString("<html></html>"), "accounts")
	if out := logBuf.String(); !strings.Contains(out, "write accounts page") || !strings.Contains(out, "client gone") {
		t.Errorf("log = %q, want the failed write of the accounts page", out)
	}
}
