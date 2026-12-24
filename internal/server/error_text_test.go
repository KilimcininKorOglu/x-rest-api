package server

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"

	"x-rest-api/internal/xapi"
)

// dropFeeds removes the feeds table under the running server, so every feed
// statement fails while the API keys can still be read.
func (g *feedRig) dropFeeds() {
	g.t.Helper()
	db, err := sql.Open("sqlite", g.dbPath)
	if err != nil {
		g.t.Fatalf("open database: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			g.t.Errorf("close database: %v", err)
		}
	}()
	if _, err := db.Exec(`DROP TABLE feeds`); err != nil {
		g.t.Fatalf("drop feeds: %v", err)
	}
}

// expectHidden checks w has the status and its body holds none of the words.
func expectHidden(t *testing.T, w *httptest.ResponseRecorder, status int, label string, words ...string) {
	t.Helper()
	if w.Code != status {
		t.Errorf("%s: status %d body %s, want %d", label, w.Code, w.Body.String(), status)
	}
	for _, word := range words {
		if strings.Contains(w.Body.String(), word) {
			t.Errorf("%s: body %s holds %q", label, w.Body.String(), word)
		}
	}
}

// TestDatabaseErrorStaysInTheLogs checks a request the database fails is a 500
// of this server, not a 502 of x.com, that neither a key holder nor the keyless
// reader of a feed gets the database's words, and that the request log has them.
func TestDatabaseErrorStaysInTheLogs(t *testing.T) {
	g := newFeedRig(t)
	_, token := g.create("k-alice", userFeed)
	g.dropFeeds()
	auth := []string{"Authorization", "Bearer k-alice"}
	for _, c := range [][3]string{
		{http.MethodPost, "/v1/feeds", userFeed},
		{http.MethodGet, "/v1/feeds", ""},
		{http.MethodDelete, "/v1/feeds/1", ""},
		{http.MethodGet, "/feeds/" + token, ""},
	} {
		w := g.send(c[0], c[1], c[2], auth...)
		expectHidden(t, w, http.StatusInternalServerError, c[0]+" "+c[1], "table", "SQL", "feed")
	}
	if rows := loggedRows(t, g); !strings.Contains(rows[0].Error, "no such table") {
		t.Errorf("logged error %q, want the reason of the database", rows[0].Error)
	}
}

// TestUnreadableReplyStaysInTheLogs checks a reply of x.com the server cannot
// parse is a 502 that names no parser and no x.com operation.
func TestUnreadableReplyStaysInTheLogs(t *testing.T) {
	s := statusServer(t, &statusFake{status: http.StatusOK, body: "not json"})
	w := sendWrite(t, s, http.MethodGet, "/v1/topics/12", "")
	expectHidden(t, w, http.StatusBadGateway, "topic", "decode", "invalid character", "TopicByRestId")
}

// TestRefusalOfXReachesTheCaller checks the caller gets x.com's own sentence
// when x.com reports a failure beside a reply without the result.
func TestRefusalOfXReachesTheCaller(t *testing.T) {
	s := statusServer(t, &statusFake{status: http.StatusOK, body: `{"data":{"create_tweet":{"id":"1"}},"errors":[{"message":"Example refusal"}]}`})
	w := sendWrite(t, s, http.MethodPost, "/v1/tweets", `{"text":"hi"}`)
	if w.Code != http.StatusBadGateway {
		t.Errorf("status %d, want 502", w.Code)
	}
	expectMessage(t, w, "Example refusal", "tweet")
}

// altTextOffline is x.com that takes an upload and then cannot be reached for
// the alt text.
type altTextOffline struct{ mediaFake }

func (f *altTextOffline) Do(req *fhttp.Request) (*fhttp.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/media/metadata/create.json") {
		return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	}
	return f.mediaFake.Do(req)
}

// TestUploadNamesMediaWhenXGoesOffline checks the caller learns the id of media
// that x.com stored, though the reason of the failed alt text stays in the logs.
func TestUploadNamesMediaWhenXGoesOffline(t *testing.T) {
	m := &altTextOffline{mediaFake{t: t}}
	s := mediaServer(t, &m.mediaFake)
	s.sess = xapi.NewSessionWithClient(m, "pinned")
	w := sendUpload(t, s, "x")
	expectHidden(t, w, http.StatusBadGateway, "upload", "127.0.0.1")
	expectMessage(t, w, "media 5 uploaded without alt text", "upload")
}

// TestUploadWithoutADiskIsAServerError checks an upload the server cannot keep
// on its disk is a 500 without the path, not a 400 that blames the form, and
// that nothing goes to x.com.
func TestUploadWithoutADiskIsAServerError(t *testing.T) {
	m := &mediaFake{t: t}
	s := mediaServer(t, m)
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("TMPDIR", missing)
	// net/http keeps up to 32 MiB of a form in memory and writes the rest to disk.
	w := sendFile(t, s, "a.png", "image/png", strings.Repeat("x", 48<<20))
	expectHidden(t, w, http.StatusInternalServerError, "upload", missing, "missing multipart")
	if len(m.calls) != 0 {
		t.Errorf("x.com calls %v, want none", m.calls)
	}
}
