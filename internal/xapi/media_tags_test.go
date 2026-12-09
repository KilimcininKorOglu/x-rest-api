package xapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

// tenIDs returns n distinct numeric user ids.
func tenIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprint(100 + i)
	}
	return ids
}

// TestCheckMediaTagsRefusesWhatTheWebClientCannotSend checks the web client's
// rules: at most 10 users, each once, by numeric id. x.com stored 11 tags and
// repeated ids, and answered a non-numeric id with an error and no tweet.
func TestCheckMediaTagsRefusesWhatTheWebClientCannotSend(t *testing.T) {
	cases := map[string][]string{
		"eleven":       tenIDs(11),
		"twice":        {"100", "101", "100"},
		"letters":      {"abc"},
		"empty":        {""},
		"negative":     {"-1"},
		"space":        {"12 "},
		"past int64":   {"9223372036854775808"},
		"leading plus": {"+12"},
	}
	for name, ids := range cases {
		if err := CheckMediaTags(ids); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s %v: err %v, want ErrBadInput", name, ids, err)
		}
	}
}

// TestCheckMediaTagsAcceptsTheLimit checks no tags and ten distinct ids pass.
func TestCheckMediaTagsAcceptsTheLimit(t *testing.T) {
	for _, ids := range [][]string{nil, {"12"}, tenIDs(10)} {
		if err := CheckMediaTags(ids); err != nil {
			t.Errorf("%v: %v, want no error", ids, err)
		}
	}
}

// TestCreateTweetRefusesTagsWithoutMedia checks tags on a tweet with no media
// are refused before any request: x.com tags users in an attached item.
func TestCreateTweetRefusesTagsWithoutMedia(t *testing.T) {
	fake := &altClient{status: http.StatusOK, body: createdTweetReply}
	_, err := altXClient(fake).CreateTweet("hi", "", nil, []string{"12"}, "")
	if !errors.Is(err, ErrBadInput) || len(fake.reqs) != 0 {
		t.Errorf("err %v, %d requests, want ErrBadInput and no request", err, len(fake.reqs))
	}
}

// TestCreateTweetRefusesBadTagsBeforeRequest checks a refused tag list sends
// nothing, so no tweet is posted without the tags the caller asked for.
func TestCreateTweetRefusesBadTagsBeforeRequest(t *testing.T) {
	fake := &altClient{status: http.StatusOK, body: createdTweetReply}
	_, err := altXClient(fake).CreateTweet("", "", []string{"5"}, []string{"abc"}, "")
	if !errors.Is(err, ErrBadInput) || len(fake.reqs) != 0 {
		t.Errorf("err %v, %d requests, want ErrBadInput and no request", err, len(fake.reqs))
	}
}

const createdTweetReply = `{"data":{"create_tweet":{"tweet_results":{"result":{"__typename":"Tweet","rest_id":"40","legacy":{"full_text":"hi"}}}}}}`

// sentMediaEntities posts a tweet through a fake and returns the
// media_entities of the CreateTweet request.
func sentMediaEntities(t *testing.T, mediaIDs, tags []string) []map[string]any {
	t.Helper()
	fake := &altClient{status: http.StatusOK, body: createdTweetReply}
	if _, err := altXClient(fake).CreateTweet("", "", mediaIDs, tags, ""); err != nil {
		t.Fatalf("CreateTweet: %v", err)
	}
	if len(fake.bodies) != 1 {
		t.Fatalf("%d requests, want 1", len(fake.bodies))
	}
	var body struct {
		Variables struct {
			Media struct {
				Entities []map[string]any `json:"media_entities"`
			} `json:"media"`
		} `json:"variables"`
	}
	if err := json.Unmarshal([]byte(fake.bodies[0]), &body); err != nil {
		t.Fatalf("request body %s: %v", fake.bodies[0], err)
	}
	return body.Variables.Media.Entities
}

// TestCreateTweetTagsEveryMedia checks the web client's request shape: every
// media entity carries the media id as a number and the same tagged_users list.
func TestCreateTweetTagsEveryMedia(t *testing.T) {
	ents := sentMediaEntities(t, []string{"5", "6"}, []string{"12", "13"})
	if len(ents) != 2 {
		t.Fatalf("%d media entities, want 2", len(ents))
	}
	for i, want := range []float64{5, 6} {
		if ents[i]["media_id"] != want {
			t.Errorf("entity %d media_id %v (%T), want the number %v", i, ents[i]["media_id"], ents[i]["media_id"], want)
		}
		if got := ents[i]["tagged_users"]; !reflect.DeepEqual(got, []any{"12", "13"}) {
			t.Errorf("entity %d tagged_users %v, want [12 13]", i, got)
		}
	}
}

// TestCreateTweetSendsNoTagKeyWithoutTags checks a tweet without tags sends no
// tagged_users key, as the web client does.
func TestCreateTweetSendsNoTagKeyWithoutTags(t *testing.T) {
	ents := sentMediaEntities(t, []string{"5"}, nil)
	if len(ents) != 1 {
		t.Fatalf("%d media entities, want 1", len(ents))
	}
	if _, ok := ents[0]["tagged_users"]; ok {
		t.Errorf("entity %v has tagged_users, want no key", ents[0])
	}
}

// taggedMediaLegacy is a tweet legacy object with a tagged photo and a tagged
// video, in the shape x.com stored a tag: features.all.tags.
const taggedMediaLegacy = `{"extended_entities":{"media":[
 {"type":"photo","media_url_https":"https://pbs.twimg.com/media/a.jpg",
  "features":{"all":{"tags":[{"user_id":"12","name":"Alice","screen_name":"alice","type":"user"}]}}},
 {"type":"video","media_url_https":"https://pbs.twimg.com/media/b.jpg",
  "features":{"all":{"tags":[{"user_id":"13","name":"Bob","screen_name":"bob","type":"user"},{"name":"no id"}]}},
  "video_info":{"variants":[]}},
 {"type":"photo","media_url_https":"https://pbs.twimg.com/media/c.jpg"}]}}`

// TestParseMediaReadsTags checks photos and videos list the users x.com
// stored as tagged, skip a tag without a user id, and a photo with no tags
// lists none.
func TestParseMediaReadsTags(t *testing.T) {
	var legacy map[string]any
	if err := json.Unmarshal([]byte(taggedMediaLegacy), &legacy); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	m := parseMedia(legacy)
	if m == nil || len(m.Photos) != 2 || len(m.Videos) != 1 {
		t.Fatalf("media %+v, want 2 photos and 1 video", m)
	}
	want := map[string][]MediaTag{
		"photo": {{UserID: "12", ScreenName: "alice", Name: "Alice"}},
		"video": {{UserID: "13", ScreenName: "bob", Name: "Bob"}},
		"plain": nil,
	}
	got := map[string][]MediaTag{"photo": m.Photos[0].Tags, "video": m.Videos[0].Tags, "plain": m.Photos[1].Tags}
	for k := range want {
		if !reflect.DeepEqual(got[k], want[k]) {
			t.Errorf("%s tags %+v, want %+v", k, got[k], want[k])
		}
	}
}
