package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"x-rest-api/internal/store"
)

// testMediaLimit is a file limit of two upload chunks, so a test needs no
// 512 MiB file.
const testMediaLimit = 5 << 20

// countingReader counts the bytes the server takes of a request body.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// uploadOf sends a file of size bytes to a server whose limit is
// testMediaLimit. It returns the reply, x.com's calls and how many bytes of the
// request the server read.
func uploadOf(t *testing.T, size int) (*httptest.ResponseRecorder, *mediaFake, int64) {
	t.Helper()
	return uploadForm(t, "file", size, testMediaLimit)
}

// uploadForm is uploadOf with the name of the form field and the file limit.
func uploadForm(t *testing.T, field string, size int, limit int64) (*httptest.ResponseRecorder, *mediaFake, int64) {
	t.Helper()
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	fw, err := mw.CreateFormFile(field, "clip.mp4")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	content := make([]byte, size)
	copy(content, mp4File)
	if _, err := fw.Write(content); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close form: %v", err)
	}

	m := &mediaFake{t: t, metaStatus: http.StatusOK}
	s := mediaServer(t, m)
	s.mediaLimit = limit
	body := &countingReader{r: &form}
	req, ri := withReqInfo(httptest.NewRequest(http.MethodPost, "/v1/media", body))
	ri.apiKey = &store.APIKey{CanWrite: true}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	s.uploadMedia(uploadRecorder{w}, req)
	assertAccountUntouched(t, s)
	return w, m, body.n
}

// TestUploadOverTheLimitIsRefused checks a file one byte over the limit is a
// 400 and nothing reaches x.com: cut to the limit, it would be posted broken
// under a 201.
func TestUploadOverTheLimitIsRefused(t *testing.T) {
	w, m, _ := uploadOf(t, testMediaLimit+1)
	if w.Code != http.StatusBadRequest || len(m.calls) != 0 {
		t.Errorf("status %d, x.com calls %v, want 400 and none", w.Code, m.calls)
	}
	expectMessage(t, w, "larger than 5 MiB", "file over the limit")
}

// TestUploadStopsReadingAtTheLimit checks the server gives up on a form far
// over the limit instead of writing all of it to its disk first.
func TestUploadStopsReadingAtTheLimit(t *testing.T) {
	w, m, read := uploadOf(t, testMediaLimit+(8<<20))
	if w.Code != http.StatusBadRequest || len(m.calls) != 0 {
		t.Errorf("status %d, x.com calls %v, want 400 and none", w.Code, m.calls)
	}
	expectMessage(t, w, "larger than 5 MiB", "form over the limit")
	if most := int64(testMediaLimit + (2 << 20)); read > most {
		t.Errorf("the server read %d bytes, want at most %d", read, most)
	}
}

// TestUploadLeavesNoTemporaryFile checks the copy net/http writes to disk of a
// file over 32 MiB is gone after the reply, whatever the reply is. The HTTP
// server does not remove it: it looks at its own request, and the handler
// parses the form on a copy made by WithContext.
func TestUploadLeavesNoTemporaryFile(t *testing.T) {
	const limit = 36 << 20
	cases := map[string]struct {
		field string
		size  int
		code  int
	}{
		"sent to x.com":   {"file", limit, http.StatusCreated},
		"over the limit":  {"file", limit + 1, http.StatusBadRequest},
		"wrong form name": {"media", limit, http.StatusBadRequest},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)
			w, _, _ := uploadForm(t, c.field, c.size, limit)
			if w.Code != c.code {
				t.Errorf("status %d, body %s, want %d", w.Code, w.Body.String(), c.code)
			}
			left, err := filepath.Glob(filepath.Join(dir, "multipart-*"))
			if err != nil {
				t.Fatalf("list temporary files: %v", err)
			}
			if len(left) != 0 {
				t.Errorf("temporary files left: %v", left)
			}
		})
	}
}

// TestUploadAtTheLimitIsSent checks a file of exactly the limit goes to x.com:
// INIT, two chunks and FINALIZE.
func TestUploadAtTheLimitIsSent(t *testing.T) {
	w, m, _ := uploadOf(t, testMediaLimit)
	if w.Code != http.StatusCreated || len(m.calls) != 4 {
		t.Errorf("status %d, x.com calls %v, body %s, want 201 after four calls", w.Code, m.calls, w.Body.String())
	}
}
