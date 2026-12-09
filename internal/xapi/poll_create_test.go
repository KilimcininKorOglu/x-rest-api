package xapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"reflect"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// hostFake answers caps.x.com requests with card and every other request with
// tweet, recording each request in order.
type hostFake struct {
	tls_client.HttpClient
	cardStatus  int
	card, tweet string
	reqs        []*http.Request
	bodies      []string
}

func (h *hostFake) Do(req *http.Request) (*http.Response, error) {
	b, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	h.reqs = append(h.reqs, req)
	h.bodies = append(h.bodies, string(b))
	status, body := http.StatusOK, h.tweet
	if req.URL.Host == "caps.x.com" {
		status, body = h.cardStatus, h.card
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func hostXClient(h *hostFake) *XClient {
	return NewClientFor(NewSessionWithClient(h, "pinned"), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
}

// cardData decodes the card_data form field of a card create request.
func cardData(t *testing.T, body string) map[string]any {
	t.Helper()
	form, err := url.ParseQuery(body)
	if err != nil {
		t.Fatalf("card create body %q: %v", body, err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(form.Get("card_data")), &data); err != nil {
		t.Fatalf("card_data %q: %v", form.Get("card_data"), err)
	}
	return data
}

// TestPostTweetCreatesThePollCardFirst checks a poll is posted as the web
// client's createPoll does: card_data to caps.x.com/v2/cards/create.json with
// the card name for the choice count, the default one-day duration when none
// is given, and then CreateTweet with the card_uri x.com returned.
func TestPostTweetCreatesThePollCardFirst(t *testing.T) {
	cases := []struct {
		poll PollRequest
		want map[string]any
	}{
		{PollRequest{Choices: []string{"yes", "no"}}, map[string]any{
			"twitter:card": "poll2choice_text_only", "twitter:api:api:endpoint": "1", "twitter:long:duration_minutes": 1440.0,
			"twitter:string:choice1_label": "yes", "twitter:string:choice2_label": "no",
		}},
		{PollRequest{Choices: []string{"a", "b", "c", "d"}, DurationMinutes: 30}, map[string]any{
			"twitter:card": "poll4choice_text_only", "twitter:api:api:endpoint": "1", "twitter:long:duration_minutes": 30.0,
			"twitter:string:choice1_label": "a", "twitter:string:choice2_label": "b",
			"twitter:string:choice3_label": "c", "twitter:string:choice4_label": "d",
		}},
	}
	for _, c := range cases {
		h := &hostFake{cardStatus: http.StatusOK, card: `{"card_uri":"card://7","status":"OK"}`, tweet: createdTweetReply}
		if _, err := hostXClient(h).PostTweet(TweetRequest{Text: "question", Poll: &c.poll}); err != nil {
			t.Fatalf("PostTweet(%v): %v", c.poll, err)
		}
		if len(h.reqs) != 2 || h.reqs[0].URL.String() != pollCardCreateURL {
			t.Fatalf("%v: requests %v; want the card create first, then CreateTweet", c.poll, h.reqs)
		}
		if got := cardData(t, h.bodies[0]); !reflect.DeepEqual(got, c.want) {
			t.Errorf("card_data = %v; want %v", got, c.want)
		}
		var tweet struct {
			Variables map[string]any `json:"variables"`
		}
		if err := json.Unmarshal([]byte(h.bodies[1]), &tweet); err != nil {
			t.Fatalf("CreateTweet body: %v", err)
		}
		if tweet.Variables["card_uri"] != "card://7" || tweet.Variables["tweet_text"] != "question" {
			t.Errorf("CreateTweet variables %v; want card_uri card://7 and the text", tweet.Variables)
		}
	}
}

// TestPollRulesRefuseBeforeAnyRequest checks every poll the composer would not
// send is refused with ErrBadInput before any request: x.com answers a count
// or duration outside the composer's limits with HTTP 500 and a blank or
// longer choice with 400. The limits themselves pass.
func TestPollRulesRefuseBeforeAnyRequest(t *testing.T) {
	poll := func(minutes int, choices ...string) *PollRequest {
		return &PollRequest{Choices: choices, DurationMinutes: minutes}
	}
	bad := map[string]TweetRequest{
		"one choice":       {Text: "q", Poll: poll(0, "yes")},
		"five choices":     {Text: "q", Poll: poll(0, "a", "b", "c", "d", "e")},
		"blank choice":     {Text: "q", Poll: poll(0, "", "no")},
		"spaces":           {Text: "q", Poll: poll(0, "yes", "   ")},
		"26 characters":    {Text: "q", Poll: poll(0, strings.Repeat("x", 26), "no")},
		"26 UTF-16 units":  {Text: "q", Poll: poll(0, strings.Repeat("😀", 13), "no")},
		"4 minutes":        {Text: "q", Poll: poll(4, "a", "b")},
		"10081 minutes":    {Text: "q", Poll: poll(10081, "a", "b")},
		"negative minutes": {Text: "q", Poll: poll(-5, "a", "b")},
		"with media":       {Text: "q", MediaIDs: []string{"30"}, Poll: poll(0, "a", "b")},
		"with a quote":     {Text: "q", QuoteOf: "20", Poll: poll(0, "a", "b")},
	}
	for label, req := range bad {
		h := &hostFake{cardStatus: http.StatusOK, card: `{"card_uri":"card://7"}`, tweet: createdTweetReply}
		if _, err := hostXClient(h).PostTweet(req); !errors.Is(err, ErrBadInput) || len(h.reqs) != 0 {
			t.Errorf("%s: error %v, %d requests; want ErrBadInput and none", label, err, len(h.reqs))
		}
	}
	good := map[string]TweetRequest{
		"25 characters":   {Text: "q", Poll: poll(0, strings.Repeat("x", 25), "no")},
		"24 UTF-16 units": {Text: "q", Poll: poll(0, strings.Repeat("😀", 12), "no")},
		"5 minutes":       {Text: "q", Poll: poll(5, "a", "b")},
		"7 days":          {Text: "q", Poll: poll(10080, "a", "b", "c", "d")},
		"same choices":    {Text: "q", Poll: poll(0, "a", "a")},
	}
	for label, req := range good {
		if err := CheckTweetRequest(req); err != nil {
			t.Errorf("%s: %v; want it to pass", label, err)
		}
	}
}

// TestPostTweetStopsWhenTheCardFails checks no tweet is posted when x.com
// refuses the card or answers without a card:// uri.
func TestPostTweetStopsWhenTheCardFails(t *testing.T) {
	cases := map[string]*hostFake{
		"500 code 131": {cardStatus: http.StatusInternalServerError, card: `{"errors":[{"message":"Internal error","code":131}]}`},
		"400":          {cardStatus: http.StatusBadRequest, card: `{"error_type":"FailedValidation","message":"twitter:string:choice1_label -> BadValue","status":"FAILURE"}`},
		"no card uri":  {cardStatus: http.StatusOK, card: `{"status":"OK"}`},
		"other scheme": {cardStatus: http.StatusOK, card: `{"card_uri":"https://example.com/7","status":"OK"}`},
	}
	for label, h := range cases {
		h.tweet = createdTweetReply
		if _, err := hostXClient(h).PostTweet(TweetRequest{Text: "q", Poll: &PollRequest{Choices: []string{"a", "b"}}}); err == nil || len(h.reqs) != 1 {
			t.Errorf("%s: error %v, %d requests; want an error and only the card request", label, err, len(h.reqs))
		}
	}
}
