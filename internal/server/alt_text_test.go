package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// The alt text rules come from x.com's media/metadata/create.json, measured
// live: a JSON body {media_id, alt_text: {text}}, at most 1000 UTF-16 code
// units, 404 code 34 for a media id the account has no media under, 200 for an
// empty text that leaves the old alt text in place, and a text of spaces
// stored as unreadable alt text.

const metadataPath = "api.x.com/1.1/media/metadata/create.json"

// mediaFake is x.com for media writes: every upload call gets media id 5, and
// the alt text call gets metaStatus and metaBody.
type mediaFake struct {
	tls_client.HttpClient
	t          *testing.T
	metaStatus int
	metaBody   string
	calls      []string
	bodies     []string // of the upload calls
	metaBodies []map[string]any
}

func (m *mediaFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	call := req.URL.Host + req.URL.Path
	m.calls = append(m.calls, call)
	status, body := http.StatusOK, `{"media_id_string":"5"}`
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		m.t.Fatalf("read the body of %s: %v", call, err)
	}
	if call != metadataPath {
		m.bodies = append(m.bodies, string(raw))
	} else {
		status, body = m.metaStatus, m.metaBody
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			m.t.Fatalf("decode alt text body %q: %v", raw, err)
		}
		m.metaBodies = append(m.metaBodies, got)
	}
	return &fhttp.Response{StatusCode: status, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// metaCalls counts the alt text calls the fake got.
func (m *mediaFake) metaCalls() int {
	n := 0
	for _, c := range m.calls {
		if c == metadataPath {
			n++
		}
	}
	return n
}

// mediaServer is a server with writes on, account alice, and x.com faked by m.
func mediaServer(t *testing.T, m *mediaFake) *Server {
	t.Helper()
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	if _, err := st.CreateAccount("alice", "token", "ct0", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	if err := st.SetSetting(store.SettingEnableWrites, "true"); err != nil {
		t.Fatalf("set enable_writes: %v", err)
	}
	return NewServer(st, xapi.NewSessionWithClient(m, "pinned"))
}

// wantAltBody checks the one alt text call sent media id 5 and text.
func wantAltBody(t *testing.T, m *mediaFake, text string) {
	t.Helper()
	want := map[string]any{"media_id": "5", "alt_text": map[string]any{"text": text}}
	if len(m.metaBodies) != 1 || !reflect.DeepEqual(m.metaBodies[0], want) {
		t.Errorf("alt text bodies %v, want one %v", m.metaBodies, want)
	}
}

// TestSetAltTextRoute checks the route sends the text for the path's media id
// and answers with both.
func TestSetAltTextRoute(t *testing.T) {
	m := &mediaFake{t: t, metaStatus: http.StatusOK}
	s := mediaServer(t, m)
	w := sendWrite(t, s, http.MethodPost, "/v1/media/5/alt-text", `{"text":"A gray square"}`)
	if w.Code != http.StatusOK || len(m.calls) != 1 {
		t.Fatalf("status %d calls %v body %s, want 200 after one call", w.Code, m.calls, w.Body.String())
	}
	wantAltBody(t, m, "A gray square")
	if !strings.Contains(w.Body.String(), `"media_id":"5"`) || !strings.Contains(w.Body.String(), `"alt_text":"A gray square"`) {
		t.Errorf("body %s, want media_id 5 and the alt text", w.Body.String())
	}
}

// altTextsRefused lists texts x.com refuses or ignores.
func altTextsRefused() map[string]string {
	return map[string]string{
		"empty":               "",
		"spaces":              "   ",
		"1001 ASCII":          strings.Repeat("a", 1001),
		"501 emoji":           strings.Repeat("😀", 501),
		"999 ASCII and emoji": strings.Repeat("a", 999) + "😀",
	}
}

// TestSetAltTextRefusesBadBody checks a body x.com would refuse or ignore is a
// 400 before any x.com call, with the account untouched.
func TestSetAltTextRefusesBadBody(t *testing.T) {
	bodies := map[string]string{"not JSON": `{`, "no text": `{}`, "text not a string": `{"text":5}`}
	for name, text := range altTextsRefused() {
		b, err := json.Marshal(map[string]string{"text": text})
		if err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
		bodies[name] = string(b)
	}
	for name, body := range bodies {
		m := &mediaFake{t: t, metaStatus: http.StatusOK}
		s := mediaServer(t, m)
		w := sendWrite(t, s, http.MethodPost, "/v1/media/5/alt-text", body)
		if w.Code != http.StatusBadRequest || len(m.calls) != 0 {
			t.Errorf("%s: status %d calls %v body %s, want 400 and no x.com call", name, w.Code, m.calls, w.Body.String())
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, name)
	}
}

// TestSetAltTextRefusesBadID checks a media id that is not a numeric id is a
// 400 before any x.com call. x.com answers such an id with 400 "media_id field
// must be a number".
func TestSetAltTextRefusesBadID(t *testing.T) {
	for _, id := range []string{"abc", "12a", "-5", "%2B12", "%00", "9223372036854775808"} {
		m := &mediaFake{t: t, metaStatus: http.StatusOK}
		s := mediaServer(t, m)
		w := sendWrite(t, s, http.MethodPost, "/v1/media/"+id+"/alt-text", `{"text":"x"}`)
		if w.Code != http.StatusBadRequest || len(m.calls) != 0 {
			t.Errorf("id %s: status %d calls %v body %s, want 400 and no x.com call", id, w.Code, m.calls, w.Body.String())
		}
		assertAccountUntouched(t, s)
	}
}

// TestSetAltTextAcceptsTheLimit checks texts at x.com's limit reach x.com.
func TestSetAltTextAcceptsTheLimit(t *testing.T) {
	for _, text := range []string{strings.Repeat("a", 1000), strings.Repeat("😀", 500), strings.Repeat("中", 1000)} {
		m := &mediaFake{t: t, metaStatus: http.StatusOK}
		s := mediaServer(t, m)
		b, err := json.Marshal(map[string]string{"text": text})
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		if w := sendWrite(t, s, http.MethodPost, "/v1/media/5/alt-text", string(b)); w.Code != http.StatusOK || m.metaCalls() != 1 {
			t.Errorf("%.12q...: status %d calls %v, want 200 after one call", text, w.Code, m.calls)
		}
	}
}

const unknownMediaReply = `{"errors":[{"message":"Sorry, that page does not exist","code":34}]}`

// TestSetAltTextUnknownMediaIs404 checks x.com's 404 code 34 is a 404 that
// leaves the account enabled and unlocked.
func TestSetAltTextUnknownMediaIs404(t *testing.T) {
	m := &mediaFake{t: t, metaStatus: http.StatusNotFound, metaBody: unknownMediaReply}
	s := mediaServer(t, m)
	w := sendWrite(t, s, http.MethodPost, "/v1/media/1/alt-text", `{"text":"x"}`)
	if w.Code != http.StatusNotFound || len(m.calls) != 1 {
		t.Errorf("status %d calls %v body %s, want 404 after one call", w.Code, m.calls, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "unknown media")
}

// TestSetAltTextRefusesReadOnlyKey checks a key without write permission gets
// 403 with a valid body, before any x.com call.
func TestSetAltTextRefusesReadOnlyKey(t *testing.T) {
	m := &mediaFake{t: t, metaStatus: http.StatusOK}
	s := mediaServer(t, m)
	w := sendReadOnly(s, "/v1/media/5/alt-text", `{"text":"x"}`)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "not allowed to write") || len(m.calls) != 0 {
		t.Errorf("status %d calls %v body %s, want 403 not allowed to write and no x.com call", w.Code, m.calls, w.Body.String())
	}
	assertAccountUntouched(t, s)
}

// TestSetAltTextChecksInputBeforeKey checks a bad media id or a blank text is
// a 400 even for a key without write permission: the input is checked before
// the key, as on the other id-keyed writes.
func TestSetAltTextChecksInputBeforeKey(t *testing.T) {
	cases := map[string]string{"/v1/media/abc/alt-text": `{"text":"x"}`, "/v1/media/5/alt-text": `{"text":" "}`}
	for url, body := range cases {
		m := &mediaFake{t: t, metaStatus: http.StatusOK}
		s := mediaServer(t, m)
		if w := sendReadOnly(s, url, body); w.Code != http.StatusBadRequest || len(m.calls) != 0 {
			t.Errorf("%s %s: status %d calls %v body %s, want 400 and no x.com call", url, body, w.Code, m.calls, w.Body.String())
		}
		assertAccountUntouched(t, s)
	}
}

// sendReadOnly posts body to url with a key that may not write.
func sendReadOnly(s *Server, url, body string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		router.Method(rt.Method, rt.Path, rt.Handler)
	}
	req, ri := withReqInfo(httptest.NewRequest(http.MethodPost, url, strings.NewReader(body)))
	ri.apiKey = &store.APIKey{CanWrite: false}
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// uploadRecorder is a recorder that takes the read deadline an upload sets on
// its connection.
type uploadRecorder struct{ *httptest.ResponseRecorder }

func (uploadRecorder) SetReadDeadline(time.Time) error { return nil }

// sendUpload posts a multipart upload with a file and the alt_text values.
func sendUpload(t *testing.T, s *Server, alts ...string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "square.png")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	if _, err := fw.Write([]byte(pngFile)); err != nil {
		t.Fatalf("write file: %v", err)
	}
	for _, alt := range alts {
		if err := mw.WriteField("alt_text", alt); err != nil {
			t.Fatalf("alt_text field: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close form: %v", err)
	}
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		router.Method(rt.Method, rt.Path, rt.Handler)
	}
	req, ri := withReqInfo(httptest.NewRequest(http.MethodPost, "/v1/media", &buf))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	ri.apiKey = &store.APIKey{CanWrite: true}
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(uploadRecorder{w}, req)
	return w
}

// TestUploadSetsAltText checks an upload with alt_text sets it on the new
// media after the upload and answers with both.
func TestUploadSetsAltText(t *testing.T) {
	m := &mediaFake{t: t, metaStatus: http.StatusOK}
	s := mediaServer(t, m)
	w := sendUpload(t, s, "A gray square")
	if w.Code != http.StatusCreated || len(m.calls) != 4 || m.calls[3] != metadataPath {
		t.Fatalf("status %d calls %v body %s, want 201 after three upload calls and the alt text call", w.Code, m.calls, w.Body.String())
	}
	wantAltBody(t, m, "A gray square")
	if !strings.Contains(w.Body.String(), `"alt_text":"A gray square"`) {
		t.Errorf("body %s, want the alt text", w.Body.String())
	}
}

// TestUploadWithoutAltTextSendsNone checks an upload without the field makes
// no alt text call and answers with the media id only.
func TestUploadWithoutAltTextSendsNone(t *testing.T) {
	m := &mediaFake{t: t, metaStatus: http.StatusOK}
	s := mediaServer(t, m)
	w := sendUpload(t, s)
	if w.Code != http.StatusCreated || m.metaCalls() != 0 || strings.Contains(w.Body.String(), "alt_text") {
		t.Errorf("status %d calls %v body %s, want 201 with no alt text call", w.Code, m.calls, w.Body.String())
	}
}

// TestUploadRefusesBadAltText checks a bad alt_text field is a 400 before the
// upload, so no media is left without the alt text the caller asked for.
func TestUploadRefusesBadAltText(t *testing.T) {
	cases := map[string][]string{"twice": {"a", "b"}}
	for name, text := range altTextsRefused() {
		cases[name] = []string{text}
	}
	for name, alts := range cases {
		m := &mediaFake{t: t, metaStatus: http.StatusOK}
		s := mediaServer(t, m)
		if w := sendUpload(t, s, alts...); w.Code != http.StatusBadRequest || len(m.calls) != 0 {
			t.Errorf("%s: status %d calls %v body %s, want 400 and no x.com call", name, w.Code, m.calls, w.Body.String())
		}
		assertAccountUntouched(t, s)
	}
}

// TestUploadNamesMediaWhenAltTextFails checks a failed alt text call after a
// good upload answers with x.com's error and names the uploaded media id.
func TestUploadNamesMediaWhenAltTextFails(t *testing.T) {
	m := &mediaFake{t: t, metaStatus: http.StatusNotFound, metaBody: unknownMediaReply}
	s := mediaServer(t, m)
	w := sendUpload(t, s, "x")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "media 5 uploaded without alt text") {
		t.Errorf("status %d body %s, want 404 naming media 5", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "alt text after upload")
}
