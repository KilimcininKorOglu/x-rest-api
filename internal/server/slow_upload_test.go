package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// slowReader hands out its first byte, waits, then hands out the rest: an
// upload that takes longer than the server's read limit.
type slowReader struct {
	rest *bytes.Reader
	wait time.Duration
	sent bool
}

func (s *slowReader) Read(p []byte) (int, error) {
	if !s.sent {
		s.sent = true
		return s.rest.Read(p[:1])
	}
	if s.wait > 0 {
		time.Sleep(s.wait)
		s.wait = 0
	}
	return s.rest.Read(p)
}

// TestSlowUploadOutlastsReadLimit checks an authorised upload may take longer
// than the read limit every other request has. It runs through Routes on a
// real listener, because only a real connection has deadlines and every writer
// the middleware wraps must pass them on.
func TestSlowUploadOutlastsReadLimit(t *testing.T) {
	const readLimit = time.Second
	m := &mediaFake{t: t, metaStatus: http.StatusOK}
	s := mediaServer(t, m)
	if _, err := s.store.CreateAPIKey("writer", "test-key", true, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	handler, err := s.Routes(http.NotFoundHandler())
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	ts := httptest.NewUnstartedServer(handler)
	ts.Config.ReadTimeout = readLimit
	ts.Start()
	defer ts.Close()

	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	fw, err := mw.CreateFormFile("file", "square.png")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	if _, err := fw.Write([]byte("PNG bytes")); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close form: %v", err)
	}

	body := &slowReader{rest: bytes.NewReader(form.Bytes()), wait: readLimit + readLimit/2}
	status, reply := postUpload(t, ts.URL+"/v1/media", mw.FormDataContentType(), body)
	if status != http.StatusCreated {
		t.Errorf("status %d body %s, want 201", status, reply)
	}
}

// postUpload posts body as alice with the key test-key and returns the reply.
func postUpload(t *testing.T, url, contentType string, body io.Reader) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer test-key")
	req.Header.Set("X-Account", "alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	reply, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close reply: %v", err)
	}
	return resp.StatusCode, reply
}
