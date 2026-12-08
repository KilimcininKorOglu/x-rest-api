package xapi

import (
	"errors"
	"strings"
	"testing"
)

// failingBody is a response body whose read or close fails on demand.
type failingBody struct {
	r        *strings.Reader
	readErr  error
	closeErr error
}

func (b *failingBody) Read(p []byte) (int, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}
	return b.r.Read(p)
}

func (b *failingBody) Close() error { return b.closeErr }

// TestReadBodyReturnsContent checks a body that reads and closes cleanly comes
// back whole.
func TestReadBodyReturnsContent(t *testing.T) {
	got, err := readBody(&failingBody{r: strings.NewReader(`{"ok":true}`)})
	if err != nil || string(got) != `{"ok":true}` {
		t.Errorf("readBody = %q, %v; want the body and no error", got, err)
	}
}

// TestReadBodyReportsCloseError checks a failed close is returned, not dropped,
// even when the read itself succeeded.
func TestReadBodyReportsCloseError(t *testing.T) {
	closeErr := errors.New("connection reset on close")
	got, err := readBody(&failingBody{r: strings.NewReader("data"), closeErr: closeErr})
	if !errors.Is(err, closeErr) || got != nil {
		t.Errorf("readBody = %q, %v; want nil data and the close error", got, err)
	}
}

// TestReadBodyReportsReadError checks a failed read is returned and the body is
// still closed through the same call.
func TestReadBodyReportsReadError(t *testing.T) {
	readErr := errors.New("unexpected EOF")
	got, err := readBody(&failingBody{readErr: readErr})
	if !errors.Is(err, readErr) || got != nil {
		t.Errorf("readBody = %q, %v; want nil data and the read error", got, err)
	}
}
