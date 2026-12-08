package server

import (
	"errors"
	"strings"
	"testing"
)

// uploadFile is an uploaded file whose close fails on demand.
type uploadFile struct {
	*strings.Reader
	closeErr error
}

func (f *uploadFile) Close() error { return f.closeErr }

// TestReadUploadReturnsContent checks a file that reads and closes cleanly
// comes back whole.
func TestReadUploadReturnsContent(t *testing.T) {
	got, err := readUpload(&uploadFile{Reader: strings.NewReader("GIF89a")})
	if err != nil || string(got) != "GIF89a" {
		t.Errorf("readUpload = %q, %v; want the file and no error", got, err)
	}
}

// TestReadUploadReportsCloseError checks a failed close is returned instead of
// being dropped, so the handler answers 400 rather than uploading.
func TestReadUploadReportsCloseError(t *testing.T) {
	closeErr := errors.New("temp file close failed")
	got, err := readUpload(&uploadFile{Reader: strings.NewReader("GIF89a"), closeErr: closeErr})
	if !errors.Is(err, closeErr) || got != nil {
		t.Errorf("readUpload = %q, %v; want nil data and the close error", got, err)
	}
}
