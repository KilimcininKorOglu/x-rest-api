package admin

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// countingReader counts the bytes read from a request body.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// multipartForm is a multipart body with the token first and then a file.
func multipartForm(t *testing.T, token string, file []byte) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField(csrfField, token); err != nil {
		t.Fatalf("write token: %v", err)
	}
	fw, err := mw.CreateFormFile("file", "a.bin")
	if err != nil {
		t.Fatalf("create file part: %v", err)
	}
	if _, err := fw.Write(file); err != nil {
		t.Fatalf("write file part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

// TestPanelReadsNoLargeBody checks a panel POST cannot make the server read or
// store a large body: the panel has only small URL-encoded forms, and the check
// runs before the sign-in check. A valid token does not help, and the refused
// request deletes nothing.
func TestPanelReadsNoLargeBody(t *testing.T) {
	token := sessionCSRF(sessionA)
	large := bytes.Repeat([]byte("a"), 1<<20)
	upload, uploadType := multipartForm(t, token, large)
	urlEncoded := []byte(url.Values{csrfField: {token}, "pad": {string(large)}}.Encode())
	for _, c := range []struct {
		name, contentType string
		body              []byte
	}{
		{"multipart", uploadType, upload},
		{"URL-encoded", "application/x-www-form-urlencoded", urlEncoded},
	} {
		st, accID := signedInStore(t)
		body := &countingReader{r: bytes.NewReader(c.body)}
		req := httptest.NewRequest(http.MethodPost, "/accounts/"+strconv.FormatInt(accID, 10)+"/delete", body)
		req.Header.Set("Content-Type", c.contentType)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionA})
		rec := httptest.NewRecorder()
		New(st, nil, nil, nil).Router().ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", c.name, rec.Code)
		}
		if body.n > 128<<10 {
			t.Errorf("%s: the server read %d bytes of the body, want at most the form limit", c.name, body.n)
		}
		if _, err := st.GetAccount(accID); err != nil {
			t.Errorf("%s: account gone after a refused delete: %v", c.name, err)
		}
	}
}

// TestPanelTakesLongFormValues checks the limit leaves room for a real form: an
// account whose cookies and proxy are far longer than x.com's today.
func TestPanelTakesLongFormValues(t *testing.T) {
	st, accID := signedInStore(t)
	proxy := "http://example.com/" + strings.Repeat("a", 8<<10)
	form := url.Values{csrfField: {sessionCSRF(sessionA)}, "proxy": {proxy}}
	rec := post(New(st, nil, nil, nil), "/accounts/"+strconv.FormatInt(accID, 10)+"/proxy", form, &http.Cookie{Name: sessionCookie, Value: sessionA})
	if rec.Code == http.StatusForbidden {
		t.Errorf("status 403, want the form accepted: %s", rec.Body.String())
	}
}
