package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// pngFile and mp4File are files by their first bytes, which is all the server
// and the fake x.com look at.
const (
	pngFile = "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR pixels"
	mp4File = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp42 frames"
)

// sendFile uploads content as a file whose form part says it is of partType; an
// empty partType sends no Content-Type.
func sendFile(t *testing.T, s *Server, name, partType, content string) *httptest.ResponseRecorder {
	t.Helper()
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	header := textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="` + name + `"`}}
	if partType != "" {
		header.Set("Content-Type", partType)
	}
	part, err := mw.CreatePart(header)
	if err != nil {
		t.Fatalf("form part: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close form: %v", err)
	}
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		router.Method(rt.Method, rt.Path, rt.Handler)
	}
	req, ri := withReqInfo(httptest.NewRequest(http.MethodPost, "/v1/media", &form))
	ri.apiKey = &store.APIKey{CanWrite: true}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(uploadRecorder{w}, req)
	return w
}

// TestUploadTypeComesFromTheContent checks x.com is told the type and category
// of what the file is, whatever its form part and name say: many clients send no
// type or application/octet-stream, and media without a category cannot be
// attached to a tweet.
func TestUploadTypeComesFromTheContent(t *testing.T) {
	for _, c := range []struct{ name, partType, content, mediaType, category string }{
		{"a.png", "", pngFile, "image/png", "tweet_image"},
		{"a.png", "application/octet-stream", pngFile, "image/png", "tweet_image"},
		{"clip.mp4", "video/mp4", pngFile, "image/png", "tweet_image"},
		{"a.png", "image/png", mp4File, "video/mp4", "tweet_video"},
		{"a.jpg", "image/jpeg", "GIF89a pixels", "image/gif", "tweet_gif"},
		{"a", "not a type\"; x", mp4File, "video/mp4", "tweet_video"},
	} {
		m := &mediaFake{t: t, metaStatus: http.StatusOK}
		w := sendFile(t, mediaServer(t, m), c.name, c.partType, c.content)
		if w.Code != http.StatusCreated || len(m.bodies) != 3 {
			t.Errorf("%s as %q: status %d after %d upload calls, body %s; want 201 after 3", c.name, c.partType, w.Code, len(m.bodies), w.Body.String())
			continue
		}
		init, err := url.ParseQuery(m.bodies[0])
		if err != nil {
			t.Fatalf("parse INIT: %v", err)
		}
		if got := init.Get("media_type") + " " + init.Get("media_category"); got != c.mediaType+" "+c.category {
			t.Errorf("%s as %q: INIT names %s, want %s %s", c.name, c.partType, got, c.mediaType, c.category)
		}
		if !strings.Contains(m.bodies[1], c.content) {
			t.Errorf("%s as %q: x.com did not get the whole file", c.name, c.partType)
		}
	}
}

// TestUploadRefusesAnEmptyFile checks a file without content is the caller's
// mistake: a 400 with nothing sent, not a 502 that invites a retry.
func TestUploadRefusesAnEmptyFile(t *testing.T) {
	m := &mediaFake{t: t, metaStatus: http.StatusOK}
	s := mediaServer(t, m)
	w := sendFile(t, s, "a.png", "image/png", "")
	if w.Code != http.StatusBadRequest || len(m.calls) != 0 {
		t.Errorf("status %d, x.com calls %v, body %s, want 400 and none", w.Code, m.calls, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "empty file")
}

// TestUploadRefusesOtherContent checks a file that is no photo or video is a 400
// that names the accepted types, and never reaches x.com, even when its form part
// says it is one.
func TestUploadRefusesOtherContent(t *testing.T) {
	for name, content := range map[string]string{
		"html":   "<html><script>alert(1)</script></html>",
		"text":   "a text",
		"heic":   "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic photo",
		"zip":    "PK\x03\x04 files",
		"cut":    pngFile[:4],
		"script": "#!/bin/sh\nexit 0\n",
	} {
		m := &mediaFake{t: t, metaStatus: http.StatusOK}
		s := mediaServer(t, m)
		w := sendFile(t, s, "a.png", "image/png", content)
		if w.Code != http.StatusBadRequest || len(m.calls) != 0 {
			t.Errorf("%s: status %d, x.com calls %v, want 400 and none", name, w.Code, m.calls)
		}
		expectMessage(t, w, "JPEG, PNG, GIF, WebP, BMP, MP4 or MOV", name)
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, name)
	}
}
