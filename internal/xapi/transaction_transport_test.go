package xapi

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// scriptedClient answers Do from a list of status codes and records each
// request's transaction-id. Every other HttpClient method is left nil and must
// not be called.
type scriptedClient struct {
	tls_client.HttpClient
	statuses []int
	ids      []string
}

func (s *scriptedClient) Do(req *http.Request) (*http.Response, error) {
	// The session sets headers under lowercase keys (fhttp header order), so
	// Header.Get, which looks up the canonical form, would not find it.
	s.ids = append(s.ids, strings.Join(req.Header["x-client-transaction-id"], ""))
	status := s.statuses[len(s.ids)-1]
	body := `{"data":{}}`
	if status != http.StatusOK {
		body = ""
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// scriptedSession is a session whose key is built from the synthetic home page
// and whose upstream answers statuses in order. Its clock is past the gap that
// follows the first build, so a refusal may rebuild at once.
func scriptedSession(t *testing.T, statuses ...int) (*Session, *scriptedClient, *int) {
	t.Helper()
	g, calls, clock := countingGen(func() (string, error) { return synthHome(), nil })
	if _, _, err := g.TransactionID("GET", "/warmup"); err != nil {
		t.Fatalf("first build: %v", err)
	}
	*clock = clock.Add(txRetryAfter + time.Second)
	client := &scriptedClient{statuses: statuses}
	return &Session{client: client, gen: g}, client, calls
}

// TestCallSendsARefusedReadAgain checks a GraphQL read refused with 404 is sent
// once more, with an id from a rebuilt key, and returns the second reply.
func TestCallSendsARefusedReadAgain(t *testing.T) {
	sess, client, calls := scriptedSession(t, http.StatusNotFound, http.StatusOK)
	c := NewClientFor(sess, Account{AuthToken: "a", CT0: "b"})
	_, err := c.call("SearchTimeline", searchVars("golang", "Latest"))
	if err != nil || len(client.ids) != 2 || *calls != 2 {
		t.Fatalf("err %v, requests %d, home loads %d; want success, 2 requests, 2 loads", err, len(client.ids), *calls)
	}
	if client.ids[0] == "" || client.ids[1] == "" {
		t.Errorf("ids %q; want a transaction-id on both requests", client.ids)
	}
}

// TestCallJSONRawDoesNotRepeatAPost checks a JSON POST refused with 404 gets a
// new key for later calls but is sent only once.
func TestCallJSONRawDoesNotRepeatAPost(t *testing.T) {
	sess, client, calls := scriptedSession(t, http.StatusNotFound, http.StatusOK)
	c := NewClientFor(sess, Account{AuthToken: "a", CT0: "b"})
	_, err := c.callJSONRaw("GrokAddResponse", "https://example.com/add", "/2/grok/add_response.json", "text/plain", map[string]any{})
	var up *UpstreamError
	if !errors.As(err, &up) || up.Status != http.StatusNotFound || len(client.ids) != 1 || *calls != 2 {
		t.Errorf("err %v, requests %d, home loads %d; want the 404, 1 request and a rebuild (2 loads)", err, len(client.ids), *calls)
	}
}
