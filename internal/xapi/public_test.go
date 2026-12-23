package xapi

import (
	"strings"
	"testing"
)

const (
	synTweetBody   = `{"id_str":"30","text":"from syndication","user":{"id_str":"12","screen_name":"alice","name":"Alice"}}`
	guestTokenBody = `{"guest_token":"7"}`
	guestTweetBody = `{"data":{"tweetResult":{"result":{"__typename":"Tweet","rest_id":"30","legacy":{"id_str":"30","full_text":"from guest"}}}}}`
	guestUserBody  = `{"data":{"user":{"result":{"__typename":"User","rest_id":"12","core":{"screen_name":"alice","name":"from guest"}}}}}`
	fxTweetBody    = `{"code":200,"message":"OK","tweet":{"id":"30","text":"from fxtwitter","author":{"id":"12","screen_name":"alice","name":"Alice"}}}`
	fxUserBody     = `{"code":200,"message":"OK","user":{"id":"12","screen_name":"alice","name":"from fxtwitter","description":"bio","location":"Earth","followers":5,"following":6,"tweets":7}}`
	fxMissing      = `{"code":404,"message":"NOT_FOUND"}`
)

// publicCase is one state of the credential-free sources: what each answers,
// the requests that must go out in order, and the text of the source that wins
// ("" when none does).
type publicCase struct {
	name    string
	replies map[string][]scriptReply
	asked   string
	want    string
}

// checkPublic runs c on a fresh session, so no guest token is left from another
// case. read returns the text of the record it got; a failure must name every
// source in tiers.
func checkPublic(t *testing.T, c publicCase, tiers []string, read func(*Session) (string, error)) {
	t.Helper()
	x := &scriptX{replies: c.replies}
	got, err := read(x.session())
	if got != c.want || (err == nil) != (c.want != "") {
		t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
	}
	if x.asked() != c.asked {
		t.Errorf("%s: requests %q, want %q", c.name, x.asked(), c.asked)
	}
	for _, tier := range tiers {
		if err != nil && !strings.Contains(err.Error(), tier+":") && !strings.Contains(err.Error(), tier+" ") {
			t.Errorf("%s: error %q does not name the %s source", c.name, err, tier)
		}
	}
	checkNoCredentials(t, c.name, x)
}

// checkNoCredentials checks no request carried a session cookie, and that the
// one to the third party carried no x.com token at all.
func checkNoCredentials(t *testing.T, name string, x *scriptX) {
	t.Helper()
	for _, req := range x.reqs {
		banned := []string{"cookie", "x-csrf-token"}
		if req.URL.Host == "api.fxtwitter.com" {
			banned = append(banned, "authorization", "x-guest-token")
		}
		for key := range req.Header {
			for _, b := range banned {
				if strings.EqualFold(key, b) {
					t.Errorf("%s: request to %s carries %s", name, req.URL.Host, key)
				}
			}
		}
	}
}

// TestPublicTweetTriesXFirst checks the order of the credential-free sources of
// a tweet: syndication, a guest token, then FxTwitter. A source is asked only
// when the ones before it gave nothing, so FxTwitter, a third party, learns of
// a tweet only when x.com's own hosts could not serve it.
func TestPublicTweetTriesXFirst(t *testing.T) {
	const guest = "tweet-result activate.json TweetResultByRestId"
	noGuest := answers(`{"data":{"tweetResult":{}}}`)
	for _, c := range []publicCase{
		{"syndication", map[string][]scriptReply{"tweet-result": answers(synTweetBody), "30": answers(fxTweetBody)},
			"tweet-result", "from syndication"},
		{"guest", map[string][]scriptReply{"tweet-result": answers(`{}`), "activate.json": answers(guestTokenBody),
			"TweetResultByRestId": answers(guestTweetBody), "30": answers(fxTweetBody)},
			guest, "from guest"},
		{"fxtwitter", map[string][]scriptReply{"tweet-result": answers(`{}`), "activate.json": answers(guestTokenBody),
			"TweetResultByRestId": noGuest, "30": answers(fxTweetBody)},
			guest + " 30", "from fxtwitter"},
		{"no guest token", map[string][]scriptReply{"activate.json": answers(`{}`), "30": answers(fxTweetBody)},
			"tweet-result activate.json 30", "from fxtwitter"},
		{"none", map[string][]scriptReply{"tweet-result": answers(`{}`), "activate.json": answers(guestTokenBody),
			"TweetResultByRestId": noGuest, "30": answers(fxMissing)},
			guest + " 30", ""},
	} {
		checkPublic(t, c, []string{"syndication", "guest", "fxtwitter"}, func(s *Session) (string, error) {
			tw, err := s.PublicTweet("30")
			if tw == nil {
				return "", err
			}
			return tw.Text, err
		})
	}
}

// TestPublicUserTriesXFirst checks the same for a profile, which syndication
// does not serve.
func TestPublicUserTriesXFirst(t *testing.T) {
	const guest = "activate.json UserByScreenName"
	noGuest := answers(`{"data":{"user":{}}}`)
	for _, c := range []publicCase{
		{"guest", map[string][]scriptReply{"activate.json": answers(guestTokenBody), "UserByScreenName": answers(guestUserBody), "alice": answers(fxUserBody)},
			guest, "from guest"},
		{"fxtwitter", map[string][]scriptReply{"activate.json": answers(guestTokenBody), "UserByScreenName": noGuest, "alice": answers(fxUserBody)},
			guest + " alice", "from fxtwitter"},
		{"none", map[string][]scriptReply{"activate.json": answers(guestTokenBody), "UserByScreenName": noGuest, "alice": {{404, fxMissing}}},
			guest + " alice", ""},
	} {
		checkPublic(t, c, []string{"guest", "fxtwitter"}, func(s *Session) (string, error) {
			u, err := s.PublicUser("alice")
			if u == nil {
				return "", err
			}
			return u.Name, err
		})
	}
}

// TestFxTwitterUserFields checks each FxTwitter count lands in its own field:
// following and followers are easy to swap.
func TestFxTwitterUserFields(t *testing.T) {
	x := &scriptX{replies: map[string][]scriptReply{"alice": answers(fxUserBody)}}
	u, err := x.session().FetchUserPublic("alice")
	if err != nil {
		t.Fatalf("FetchUserPublic: %v", err)
	}
	checkFields(t, []fieldCheck{
		{"id", u.RestID, "12"},
		{"handle", u.ScreenName, "alice"},
		{"bio", u.Description, "bio"},
		{"location", u.Location, "Earth"},
		{"followers", u.FollowersCount, 5},
		{"following", u.FriendsCount, 6},
		{"tweets", u.StatusesCount, 7},
	})
}

// TestGuestReadRenewsARefusedToken checks a refused guest token is replaced once
// and the read repeated with the new one, that a second refusal ends the read,
// and that an error with another cause mints nothing.
func TestGuestReadRenewsARefusedToken(t *testing.T) {
	const once = "activate.json TweetResultByRestId"
	for _, c := range []struct {
		name  string
		reads []scriptReply
		asked string
		fails bool
	}{
		{"refused once", []scriptReply{{401, `{}`}, {200, guestTweetBody}}, once + " " + once, false},
		{"refused twice", []scriptReply{{403, `{}`}}, once + " " + once, true},
		{"server error", []scriptReply{{500, `{}`}}, once, true},
	} {
		x := &scriptX{replies: map[string][]scriptReply{
			"activate.json": answers(guestTokenBody, `{"guest_token":"8"}`), "TweetResultByRestId": c.reads}}
		_, err := x.session().FetchTweetGuest("30")
		if (err != nil) != c.fails || x.asked() != c.asked {
			t.Errorf("%s: err %v after %q; want failure %v after %q", c.name, err, x.asked(), c.fails, c.asked)
		}
		if len(x.reqs) == 4 {
			checkFields(t, []fieldCheck{{c.name + " token", strings.Join(x.reqs[3].Header["x-guest-token"], ","), "8"}})
		}
	}
}
