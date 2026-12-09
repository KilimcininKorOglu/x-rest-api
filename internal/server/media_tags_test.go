package server

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const createdTweetBody = `{"data":{"create_tweet":{"tweet_results":{"result":{"__typename":"Tweet","rest_id":"40","legacy":{"full_text":"hi","extended_entities":{"media":[{"type":"photo","media_url_https":"https://pbs.twimg.com/media/a.jpg","features":{"all":{"tags":[{"user_id":"12","name":"Alice","screen_name":"alice","type":"user"}]}}}]}}}}}}}`

// TestCreateTweetPassesTaggedUsers checks POST /v1/tweets sends tagged_users
// on the attached media and answers with the tags x.com stored.
func TestCreateTweetPassesTaggedUsers(t *testing.T) {
	rec := &opRecorder{t: t, body: createdTweetBody}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, http.MethodPost, "/v1/tweets", `{"media_ids":["5"],"tagged_users":["12","13"]}`)
	if w.Code != http.StatusCreated || len(rec.ops) != 1 || rec.ops[0] != "CreateTweet" {
		t.Fatalf("status %d ops %v body %s, want 201 after one CreateTweet", w.Code, rec.ops, w.Body.String())
	}
	want := map[string]any{"media_entities": []any{map[string]any{"media_id": float64(5), "tagged_users": []any{"12", "13"}}}, "possibly_sensitive": false}
	if got := rec.vars[0]["media"]; !reflect.DeepEqual(got, want) {
		t.Errorf("media %v, want %v", got, want)
	}
	if !strings.Contains(w.Body.String(), `"tags":[{"user_id":"12","screen_name":"alice","name":"Alice"}]`) {
		t.Errorf("body %s, want the stored tag", w.Body.String())
	}
}

// tagBodiesRefused are tweet bodies whose tags the web client would not send.
var tagBodiesRefused = map[string]string{
	"no media":    `{"text":"hi","tagged_users":["12"]}`,
	"eleven":      `{"media_ids":["5"],"tagged_users":["1","2","3","4","5","6","7","8","9","10","11"]}`,
	"twice":       `{"media_ids":["5"],"tagged_users":["12","12"]}`,
	"letters":     `{"media_ids":["5"],"tagged_users":["abc"]}`,
	"empty id":    `{"media_ids":["5"],"tagged_users":[""]}`,
	"past int64":  `{"media_ids":["5"],"tagged_users":["9223372036854775808"]}`,
	"not strings": `{"media_ids":["5"],"tagged_users":[12]}`,
}

// TestCreateTweetRefusesBadTags checks each refused tag list is a 400 before
// any x.com call, with the account left untouched.
func TestCreateTweetRefusesBadTags(t *testing.T) {
	for name, body := range tagBodiesRefused {
		rec := &opRecorder{t: t, body: createdTweetBody}
		s := writeIDServer(t, rec)
		expectRefused(t, s, rec, sendWrite(t, s, http.MethodPost, "/v1/tweets", body), name)
	}
}

// TestCreateTweetChecksTagsBeforeKey checks every refused tag list is a 400
// even for a key without write permission, as the other body checks are: the
// body is checked before the key and the account.
func TestCreateTweetChecksTagsBeforeKey(t *testing.T) {
	for name, body := range tagBodiesRefused {
		rec := &opRecorder{t: t, body: createdTweetBody}
		s := writeIDServer(t, rec)
		expectRefused(t, s, rec, sendReadOnly(s, "/v1/tweets", body), "read-only key, "+name)
	}
}
