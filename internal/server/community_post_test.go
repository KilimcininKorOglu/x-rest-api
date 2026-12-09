package server

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// TestCreateTweetPostsInACommunity checks community_id and broadcast reach
// CreateTweet as the web client sends them and the route answers 201.
func TestCreateTweetPostsInACommunity(t *testing.T) {
	rec := &opRecorder{t: t, body: createdTweet}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, http.MethodPost, "/v1/tweets", `{"text":"hi","community_id":"50","broadcast":true}`)
	want := []any{map[string]any{"group_id": "8", "domain_id": "31", "entity_id": "50"}}
	if w.Code != http.StatusCreated || len(rec.vars) != 1 {
		t.Fatalf("status %d, %d calls; want 201 and one CreateTweet", w.Code, len(rec.vars))
	}
	if !reflect.DeepEqual(rec.vars[0]["semantic_annotation_ids"], want) || rec.vars[0]["broadcast"] != true {
		t.Errorf("vars %v; want semantic_annotation_ids %v and broadcast true", rec.vars[0], want)
	}
}

// TestCreateTweetRefusesBadCommunityFields checks community fields the web
// client would not send get 400 before any x.com call, with a write key and a
// read-only key alike.
func TestCreateTweetRefusesBadCommunityFields(t *testing.T) {
	bodies := []string{
		`{"text":"hi","broadcast":true}`,
		`{"text":"hi","community_id":"abc"}`,
		`{"text":"hi","community_id":"50/../1"}`,
		`{"text":"hi","community_id":"50","reply_settings":"following"}`,
		`{"text":"hi","community_id":"50","reply_settings":"everyone"}`,
	}
	for _, body := range bodies {
		rec := &opRecorder{t: t, body: createdTweet}
		s := writeIDServer(t, rec)
		expectRefused(t, s, rec, sendWrite(t, s, http.MethodPost, "/v1/tweets", body), body)
		if w := sendReadOnlyMethod(s, http.MethodPost, "/v1/tweets", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s with a read-only key: status %d; want 400", body, w.Code)
		}
		assertAccountUntouched(t, s)
	}
}

// statusFake answers every request with one status and body.
type statusFake struct {
	tls_client.HttpClient
	status int
	body   string
	calls  int
}

func (f *statusFake) Do(*fhttp.Request) (*fhttp.Response, error) {
	f.calls++
	return &fhttp.Response{StatusCode: f.status, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

// TestCreateTweetCommunityUpstreamErrors checks x.com's answers measured live
// for a community post: a community it does not know (200, code 441) is 404 and
// a community the account is not a member of (403, code 440) is 403. Neither
// disables or locks the account.
func TestCreateTweetCommunityUpstreamErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   int
	}{
		{http.StatusOK, `{"errors":[{"message":"BadRequest: Community does not exist","code":441}],"data":{}}`, http.StatusNotFound},
		{http.StatusForbidden, `{"errors":[{"message":"Authorization: User is not authorized to post to this community","code":440}]}`, http.StatusForbidden},
	}
	for _, c := range cases {
		fake := &statusFake{status: c.status, body: c.body}
		s := statusServer(t, fake)
		if w := sendWrite(t, s, http.MethodPost, "/v1/tweets", `{"text":"hi","community_id":"50"}`); w.Code != c.want || fake.calls != 1 {
			t.Errorf("x.com %d code reply: status %d after %d calls; want %d after one", c.status, w.Code, fake.calls, c.want)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, c.body)
	}
}

// statusServer is writeIDServer with fake as x.com.
func statusServer(t *testing.T, fake tls_client.HttpClient) *Server {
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
	return NewServer(st, xapi.NewSessionWithClient(fake, "pinned"))
}
