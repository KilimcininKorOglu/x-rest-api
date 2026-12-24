package xapi

// The oEmbed reply is the embed HTML x.com serves for one tweet at
// publish.x.com/oembed. It needs no credential.
//
// Measured: x.com reads only the id of the tweet URL, so x.com/i/status/{id}
// works; an unknown id gets 404 with an HTML page; a retweet id gets the
// blockquote of the original tweet while url keeps the retweet id; the text is
// not cut. x.com ignores an option value it does not take (theme=Dark,
// align=Left, maxwidth=abc) and clamps maxwidth to 220-550, so the options are
// checked here and a bad value is refused instead of being dropped.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"

	http "github.com/bogdanfinn/fhttp"
)

const oembedURL = "https://publish.x.com/oembed"

// The maxwidth range x.com applies; a value outside it is clamped by x.com.
const (
	oembedMinWidth = 220
	oembedMaxWidth = 550
)

// oembedLangPattern is the shape of a language code. x.com writes any value
// into data-lang and renders the date in English for a code it does not know,
// so only the shape is checked.
var oembedLangPattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,4})?$`)

// OEmbed is x.com's oEmbed 1.0 reply for one tweet.
type OEmbed struct {
	URL          string `json:"url"`
	AuthorName   string `json:"author_name"`
	AuthorURL    string `json:"author_url"`
	HTML         string `json:"html"`
	Width        *int   `json:"width"`
	Height       *int   `json:"height"`
	Type         string `json:"type"`
	CacheAge     string `json:"cache_age"`
	ProviderName string `json:"provider_name"`
	ProviderURL  string `json:"provider_url"`
	Version      string `json:"version"`
}

// OEmbedOptions are the embed options x.com takes. An empty string or false
// leaves x.com's default.
type OEmbedOptions struct {
	Theme      string // light or dark
	Lang       string // language code of the widget
	Align      string // left, right, center or none
	MaxWidth   string // 220 to 550 pixels
	DNT        bool   // ask the widget not to personalize
	HideMedia  bool   // no media cards
	HideThread bool   // no parent tweet of a reply
	OmitScript bool   // no widgets.js script tag in html
}

// check refuses a value x.com would silently drop.
func (o OEmbedOptions) check() error {
	switch {
	case !slices.Contains([]string{"", "light", "dark"}, o.Theme):
		return fmt.Errorf("oembed: theme %q is not light or dark: %w", o.Theme, ErrBadInput)
	case !slices.Contains([]string{"", "left", "right", "center", "none"}, o.Align):
		return fmt.Errorf("oembed: align %q is not left, right, center or none: %w", o.Align, ErrBadInput)
	case o.Lang != "" && !oembedLangPattern.MatchString(o.Lang):
		return fmt.Errorf("oembed: lang %q is not a language code: %w", o.Lang, ErrBadInput)
	}
	return checkOEmbedWidth(o.MaxWidth)
}

// checkOEmbedWidth refuses a maxwidth that is not a plain whole number in
// x.com's range. A sign or a leading zero is refused too, because the value is
// sent to x.com as written.
func checkOEmbedWidth(v string) error {
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || strconv.Itoa(n) != v || n < oembedMinWidth || n > oembedMaxWidth {
		return fmt.Errorf("oembed: maxwidth %q is not a whole number from %d to %d: %w", v, oembedMinWidth, oembedMaxWidth, ErrBadInput)
	}
	return nil
}

// query builds the publish.x.com query for tweet id.
func (o OEmbedOptions) query(id string) url.Values {
	q := url.Values{"url": {"https://x.com/i/status/" + id}}
	for _, kv := range [][2]string{{"theme", o.Theme}, {"lang", o.Lang}, {"align", o.Align}, {"maxwidth", o.MaxWidth}} {
		if kv[1] != "" {
			q.Set(kv[0], kv[1])
		}
	}
	for name, on := range map[string]bool{"dnt": o.DNT, "hide_media": o.HideMedia, "hide_thread": o.HideThread, "omit_script": o.OmitScript} {
		if on {
			q.Set(name, "true")
		}
	}
	return q
}

// TweetOEmbed reads x.com's embed HTML for tweet id with no account. An id x.com
// has no tweet for is ErrNotFound; a bad option is ErrBadInput and sends no
// request.
func (s *Session) TweetOEmbed(id string, o OEmbedOptions) (*OEmbed, error) {
	if err := o.check(); err != nil {
		return nil, err
	}
	r, err := s.getPublic(s.client, "oembed", oembedURL+"?"+o.query(id).Encode(), "application/json")
	if err != nil {
		return nil, err
	}
	if r.status == http.StatusNotFound {
		return nil, fmt.Errorf("oembed: x.com has no tweet %s to embed: %w", id, ErrNotFound)
	}
	if r.status < 200 || r.status >= 300 {
		// x.com sends an HTML page with an error status, so the body is not
		// passed on to the caller.
		return nil, &UpstreamError{Op: "OEmbed", Status: r.status, Body: "publish.x.com sent no embed",
			RetryAfter: retryAfter(r.status, r.header)}
	}
	var e OEmbed
	if err := json.Unmarshal(r.body, &e); err != nil {
		return nil, fmt.Errorf("oembed: decode reply for tweet %s: %w", id, err)
	}
	if e.HTML == "" {
		return nil, replyErrorf("oembed: x.com sent no html for tweet %s", id)
	}
	return &e, nil
}
