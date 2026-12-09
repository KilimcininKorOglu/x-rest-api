package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// cardFake answers caps.x.com card creates with card://7 and records their
// card_data; every other request goes to the opRecorder.
type cardFake struct {
	*opRecorder
	cards []map[string]any
}

func (c *cardFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	if req.URL.Host != "caps.x.com" {
		return c.opRecorder.Do(req)
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	form, err := url.ParseQuery(string(raw))
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(form.Get("card_data")), &data); err != nil {
		return nil, err
	}
	c.cards = append(c.cards, data)
	return &fhttp.Response{StatusCode: http.StatusOK, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(`{"card_uri":"card://7","status":"OK"}`))}, nil
}

// pollServer is writeIDServer with the card fake as x.com.
func pollServer(t *testing.T, fake *cardFake) *Server {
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

const createdTweet = `{"data":{"create_tweet":{"tweet_results":{"result":{"__typename":"Tweet","rest_id":"40","legacy":{"full_text":"hi"}}}}}}`

// TestCreateTweetPostsAPoll checks a poll in POST /v1/tweets creates the card
// first and posts the tweet with its card_uri, answering 201.
func TestCreateTweetPostsAPoll(t *testing.T) {
	fake := &cardFake{opRecorder: &opRecorder{t: t, body: createdTweet}}
	s := pollServer(t, fake)
	w := sendWrite(t, s, http.MethodPost, "/v1/tweets", `{"text":"question","poll":{"choices":["yes","no","maybe"],"duration_minutes":60}}`)
	if w.Code != http.StatusCreated || len(fake.cards) != 1 || len(fake.ops) != 1 {
		t.Fatalf("status %d, %d cards, ops %v; want 201, one card and CreateTweet", w.Code, len(fake.cards), fake.ops)
	}
	card := fake.cards[0]
	if card["twitter:card"] != "poll3choice_text_only" || card["twitter:long:duration_minutes"] != 60.0 || card["twitter:string:choice3_label"] != "maybe" {
		t.Errorf("card_data %v; want a 3-choice poll of 60 minutes", card)
	}
	if fake.ops[0] != "CreateTweet" || fake.vars[0]["card_uri"] != "card://7" {
		t.Errorf("tweet sent %v %v; want CreateTweet with card_uri card://7", fake.ops, fake.vars)
	}
	assertAccountUntouched(t, s)
}

// TestCreateTweetRefusesBadPolls checks a poll the composer would not send is
// refused with 400 before any x.com call, with a write key and a read-only key
// alike, and a valid poll with a read-only key gets 403 with no call.
func TestCreateTweetRefusesBadPolls(t *testing.T) {
	bodies := []string{
		`{"poll":{"choices":["a","b"]}}`,
		`{"text":"q","media_ids":["30"],"poll":{"choices":["a","b"]}}`,
		`{"text":"q","quote_of":"20","poll":{"choices":["a","b"]}}`,
		`{"text":"q","poll":{"choices":["a"]}}`,
		`{"text":"q","poll":{"choices":["a","b","c","d","e"]}}`,
		`{"text":"q","poll":{"choices":["a"," "]}}`,
		`{"text":"q","poll":{"choices":["aaaaaaaaaaaaaaaaaaaaaaaaaa","b"]}}`,
		`{"text":"q","poll":{"choices":["a","b"],"duration_minutes":4}}`,
		`{"text":"q","poll":{"choices":["a","b"],"duration_minutes":10081}}`,
	}
	for _, body := range bodies {
		fake := &cardFake{opRecorder: &opRecorder{t: t, body: createdTweet}}
		s := pollServer(t, fake)
		w := sendWrite(t, s, http.MethodPost, "/v1/tweets", body)
		if w.Code != http.StatusBadRequest || len(fake.cards) != 0 || len(fake.ops) != 0 {
			t.Errorf("%s: status %d, %d cards, ops %v; want 400 and no x.com call", body, w.Code, len(fake.cards), fake.ops)
		}
		if w := sendReadOnlyMethod(s, http.MethodPost, "/v1/tweets", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s with a read-only key: status %d; want 400", body, w.Code)
		}
		assertAccountUntouched(t, s)
	}
	fake := &cardFake{opRecorder: &opRecorder{t: t, body: createdTweet}}
	s := pollServer(t, fake)
	if w := sendReadOnlyMethod(s, http.MethodPost, "/v1/tweets", `{"text":"q","poll":{"choices":["a","b"]}}`); w.Code != http.StatusForbidden || len(fake.cards)+len(fake.ops) != 0 {
		t.Errorf("valid poll with a read-only key: status %d, %d cards, ops %v; want 403 and no x.com call", w.Code, len(fake.cards), fake.ops)
	}
	assertAccountUntouched(t, s)
}
