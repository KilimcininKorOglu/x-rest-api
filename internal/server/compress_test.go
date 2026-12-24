package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
)

const docsBundle = "/docs-static/swagger-ui-bundle.js"

// unzip returns the text a gzip body holds.
func unzip(t *testing.T, body []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("not a gzip body: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	return plain
}

// TestTextRepliesAreCompressed checks a client that accepts gzip gets every kind
// of text reply in it, with the same content, and that caches are told the reply
// depends on Accept-Encoding.
func TestTextRepliesAreCompressed(t *testing.T) {
	g := newFeedRig(t)
	_, token := g.create("k-alice", userFeed)
	key := []string{"Authorization", "Bearer k-alice"}
	for name, c := range map[string]struct {
		target string
		hdr    []string
	}{
		"spec":        {"/openapi.json", nil},
		"docs page":   {"/docs", nil},
		"docs script": {docsBundle, nil},
		"json":        {"/v1/users/12/tweets", key},
		"csv":         {"/v1/users/12/tweets", append([]string{"Accept", mediaCSV}, key...)},
		"raw":         {"/v1/users/12/tweets", append([]string{"Accept", mediaRaw}, key...)},
		"error":       {"/v1/users/12/tweets", nil},
		"feed":        {"/feeds/" + token, nil},
	} {
		plain := g.send(http.MethodGet, c.target, "", c.hdr...)
		zipped := g.send(http.MethodGet, c.target, "", append([]string{"Accept-Encoding", "gzip, deflate, br"}, c.hdr...)...)
		if zipped.Code != plain.Code || zipped.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("%s: status %d encoding %q, want %d gzip", name, zipped.Code, zipped.Header().Get("Content-Encoding"), plain.Code)
			continue
		}
		if !bytes.Equal(unzip(t, zipped.Body.Bytes()), plain.Body.Bytes()) {
			t.Errorf("%s: the gzip reply holds another text", name)
		}
		if plain.Header().Get("Vary") != "Accept-Encoding" || zipped.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s: Vary %q and %q, want Accept-Encoding on both", name, plain.Header().Get("Vary"), zipped.Header().Get("Vary"))
		}
	}
}

// TestCompressionIsNegotiated checks a client that does not accept gzip, or asks
// for a part of a file, gets the plain bytes. RFC 9110: a q of 0 refuses an
// encoding. "deflate" names two formats in practice, so it is never sent.
func TestCompressionIsNegotiated(t *testing.T) {
	g := newFeedRig(t)
	for _, accept := range []string{"", "identity", "deflate", "br", "gzip;q=0", "gzip; q=0.0, br", "xgzip"} {
		w := g.send(http.MethodGet, "/openapi.json", "", "Accept-Encoding", accept)
		if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), g.s.spec) {
			t.Errorf("Accept-Encoding %q: encoding %q, want the plain document", accept, w.Header().Get("Content-Encoding"))
		}
	}
	full := g.send(http.MethodGet, docsBundle, "").Body.Bytes()
	part := g.send(http.MethodGet, docsBundle, "", "Accept-Encoding", "gzip", "Range", "bytes=10-29")
	if part.Code != http.StatusPartialContent || !bytes.Equal(part.Body.Bytes(), full[10:30]) {
		t.Errorf("range: status %d with %d bytes, want 206 with bytes 10 to 29", part.Code, part.Body.Len())
	}
}

// TestCompressedRepliesRevalidate checks a client that keeps a gzip reply still
// gets a 304 with no body, and that the tag is weak: RFC 9110 lets a strong tag
// name only one sequence of bytes.
func TestCompressedRepliesRevalidate(t *testing.T) {
	g := newFeedRig(t)
	for _, target := range []string{"/openapi.json", docsBundle} {
		tag := g.send(http.MethodGet, target, "", "Accept-Encoding", "gzip").Header().Get("ETag")
		if !strings.HasPrefix(tag, `W/"`) {
			t.Errorf("%s: ETag %q, want a weak tag", target, tag)
		}
		w := g.send(http.MethodGet, target, "", "Accept-Encoding", "gzip", "If-None-Match", tag)
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s: status %d, %d bytes, encoding %q; want an empty 304", target, w.Code, w.Body.Len(), w.Header().Get("Content-Encoding"))
		}
		h := g.send(http.MethodHead, target, "", "Accept-Encoding", "gzip")
		if h.Code != http.StatusOK || h.Header().Get("ETag") != tag {
			t.Errorf("HEAD %s: status %d ETag %q, want 200 with %q", target, h.Code, h.Header().Get("ETag"), tag)
		}
		// RFC 9110: a 304 names the Vary its 200 would, or a cache drops it.
		if w.Header().Get("Vary") != "Accept-Encoding" || h.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s: Vary %q on the 304 and %q on HEAD, want Accept-Encoding", target, w.Header().Get("Vary"), h.Header().Get("Vary"))
		}
	}
}
