package xapi

// Public no-auth fallback via FxTwitter (https://api.fxtwitter.com). It covers a
// single tweet and a user profile without any cookie. Only used when the account
// pool is exhausted or an authed read is rejected, and only when the operator
// opts in, because it leaks the queried id/handle to a third party.

import (
	"encoding/json"
	"fmt"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

const fxAPI = "https://api.fxtwitter.com"

type fxResponse struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Tweet   *fxTweet `json:"tweet"`
	User    *fxUser  `json:"user"`
}

type fxAuthor struct {
	ScreenName string `json:"screen_name"`
	Name       string `json:"name"`
	ID         string `json:"id"`
}

type fxTweet struct {
	ID        string   `json:"id"`
	Text      string   `json:"text"`
	Author    fxAuthor `json:"author"`
	Replies   int      `json:"replies"`
	Retweets  int      `json:"retweets"`
	Likes     int      `json:"likes"`
	Quotes    int      `json:"quotes"`
	Views     int      `json:"views"`
	CreatedAt string   `json:"created_at"`
	Lang      string   `json:"lang"`
	Quote     *fxTweet `json:"quote"`
	// any, so a non-boolean value is dropped instead of failing the decode.
	PossiblySensitive any `json:"possibly_sensitive"`
}

type fxUser struct {
	ScreenName  string `json:"screen_name"`
	Name        string `json:"name"`
	ID          string `json:"id"`
	Description string `json:"description"`
	Followers   int    `json:"followers"`
	Following   int    `json:"following"`
	Tweets      int    `json:"tweets"`
	Joined      string `json:"joined"`
	Location    string `json:"location"`
}

// FetchTweetPublic fetches one tweet by id from FxTwitter (no auth needed).
func (s *Session) FetchTweetPublic(id string) (*Tweet, error) {
	var r fxResponse
	if err := s.getFxJSON(fxAPI+"/status/"+id, &r); err != nil {
		return nil, err
	}
	if r.Code != 200 || r.Tweet == nil {
		return nil, fmt.Errorf("fxtwitter: tweet %s: code %d %s", id, r.Code, r.Message)
	}
	return fxTweetToModel(r.Tweet), nil
}

// FetchUserPublic fetches a profile by handle from FxTwitter (no auth needed).
func (s *Session) FetchUserPublic(handle string) (*XUser, error) {
	var r fxResponse
	if err := s.getFxJSON(fxAPI+"/"+handle, &r); err != nil {
		return nil, err
	}
	if r.Code != 200 || r.User == nil {
		return nil, fmt.Errorf("fxtwitter: user %s: code %d %s", handle, r.Code, r.Message)
	}
	u := r.User
	return &XUser{
		RestID:         u.ID,
		ScreenName:     u.ScreenName,
		Name:           u.Name,
		Description:    u.Description,
		FollowersCount: u.Followers,
		FriendsCount:   u.Following,
		StatusesCount:  u.Tweets,
		CreatedAt:      u.Joined,
		Location:       u.Location,
		URL:            userURL(u.ScreenName),
	}, nil
}

func fxTweetToModel(t *fxTweet) *Tweet {
	return &Tweet{
		RestID:         t.ID,
		UserScreenName: t.Author.ScreenName,
		UserName:       t.Author.Name,
		CreatedAt:      t.CreatedAt,
		Text:           t.Text,
		Lang:           t.Lang,
		ReplyCount:     t.Replies,
		RetweetCount:   t.Retweets,
		LikeCount:      t.Likes,
		QuoteCount:     t.Quotes,
		ViewCount:      t.Views,
		IsQuote:        t.Quote != nil,
		URL:            tweetURL(t.Author.ScreenName, t.ID),

		PossiblySensitive: optBool(t.PossiblySensitive),
	}
}

// getFxJSON performs a browser-like GET (no cookie) against FxTwitter.
func (s *Session) getFxJSON(url string, out any) error {
	return s.getPublicJSON("fxtwitter", url, out)
}

// getPublicJSON performs a browser-like GET with no cookie and decodes JSON.
// Every credential-free reader (syndication, FxTwitter) shares it, so the
// header order and the error shape stay identical across tiers. label prefixes
// the error so the caller can tell which tier failed.
func (s *Session) getPublicJSON(label, url string, out any) error {
	r, err := s.getPublic(s.client, label, url, "application/json")
	if err != nil {
		return err
	}
	if r.status < 200 || r.status >= 300 {
		return fmt.Errorf("%s: http %d", label, r.status)
	}
	return json.Unmarshal(r.body, out)
}

// publicReply is the reply to a GET with no cookie.
type publicReply struct {
	body   []byte
	status int
	header http.Header
}

// getPublic performs a browser-like GET with no cookie through c. label
// prefixes the message of the TransportError a request with no answer gives.
func (s *Session) getPublic(c tls_client.HttpClient, label, url, accept string) (publicReply, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return publicReply{}, err
	}
	req.Header = http.Header{
		"accept":            {accept},
		"user-agent":        {s.userAgent},
		http.HeaderOrderKey: {"accept", "user-agent"},
	}
	resp, err := c.Do(req)
	if err != nil {
		return publicReply{}, &TransportError{Err: fmt.Errorf("%s: %w", label, err)}
	}
	body, err := readBody(resp.Body)
	if err != nil {
		return publicReply{}, err
	}
	return publicReply{body: body, status: resp.StatusCode, header: resp.Header}, nil
}
