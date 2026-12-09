package xapi

import (
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// oembedReply is publish.x.com's reply in the measured shape, with synthetic
// values: width a number, height null, cache_age a string.
const oembedReply = `{"url":"https://twitter.com/example_user/status/12","author_name":"Example",` +
	`"author_url":"https://twitter.com/example_user","html":"<blockquote class=\"twitter-tweet\"><p>hello</p></blockquote>\n",` +
	`"width":550,"height":null,"type":"rich","cache_age":"3153600000","provider_name":"X",` +
	`"provider_url":"https://twitter.com","version":"1.0"}`

// oembedNotFoundPage stands in for the HTML page x.com sends with 404 for an id
// it has no tweet for.
const oembedNotFoundPage = "<!DOCTYPE html><html><body>Sorry, that page does not exist</body></html>"

// oembedQuery returns the query of the only request f received.
func oembedQuery(t *testing.T, f *synPageFake) url.Values {
	t.Helper()
	if len(f.urls) != 1 {
		t.Fatalf("requests %v; want one", f.urls)
	}
	u, err := url.Parse(f.urls[0])
	if err != nil {
		t.Fatalf("parse %s: %v", f.urls[0], err)
	}
	if u.Scheme+"://"+u.Host+u.Path != "https://publish.x.com/oembed" {
		t.Errorf("request to %s; want https://publish.x.com/oembed", u.Scheme+"://"+u.Host+u.Path)
	}
	return u.Query()
}

// TestTweetOEmbedSendsIDAndOptions checks the request names the tweet by the
// x.com/i/status form x.com accepts for any author, carries every option set,
// and the reply keeps x.com's null height and string cache_age.
func TestTweetOEmbedSendsIDAndOptions(t *testing.T) {
	f := &synPageFake{status: 200, body: oembedReply}
	s := NewSessionWithClient(f, "pinned")
	o := OEmbedOptions{Theme: "dark", Lang: "zh-cn", Align: "center", MaxWidth: "300", DNT: true, HideMedia: true, HideThread: true, OmitScript: true}
	e, err := s.TweetOEmbed("12", o)
	if err != nil {
		t.Fatalf("TweetOEmbed: %v", err)
	}
	want := url.Values{
		"url": {"https://x.com/i/status/12"}, "theme": {"dark"}, "lang": {"zh-cn"}, "align": {"center"}, "maxwidth": {"300"},
		"dnt": {"true"}, "hide_media": {"true"}, "hide_thread": {"true"}, "omit_script": {"true"},
	}
	if got := oembedQuery(t, f); !reflect.DeepEqual(got, want) {
		t.Errorf("query %v; want %v", got, want)
	}
	if f.accept != "application/json" {
		t.Errorf("accept %q; want application/json", f.accept)
	}
	if e.Width == nil || *e.Width != 550 || e.Height != nil || e.CacheAge != "3153600000" || !strings.Contains(e.HTML, "<p>hello</p>") || e.AuthorName != "Example" {
		t.Errorf("reply %+v; want width 550, no height, cache_age 3153600000, the html and author Example", e)
	}
}

// TestTweetOEmbedSendsOnlySetOptions checks an option left at its zero value is
// not sent, so x.com applies its own default.
func TestTweetOEmbedSendsOnlySetOptions(t *testing.T) {
	f := &synPageFake{status: 200, body: oembedReply}
	if _, err := NewSessionWithClient(f, "pinned").TweetOEmbed("12", OEmbedOptions{}); err != nil {
		t.Fatalf("TweetOEmbed: %v", err)
	}
	want := url.Values{"url": {"https://x.com/i/status/12"}}
	if got := oembedQuery(t, f); !reflect.DeepEqual(got, want) {
		t.Errorf("query %v; want %v", got, want)
	}
}

// TestTweetOEmbedRefusesBadOptions checks each value x.com would drop or clamp
// without a word is refused before any request. lang is written into the
// embed's data-lang attribute, so markup in it is refused too.
func TestTweetOEmbedRefusesBadOptions(t *testing.T) {
	cases := map[string]OEmbedOptions{
		"theme blue":        {Theme: "blue"},
		"theme Dark":        {Theme: "Dark"},
		"align middle":      {Align: "middle"},
		"align Left":        {Align: "Left"},
		"lang markup":       {Lang: `en"><script>`},
		"lang one letter":   {Lang: "e"},
		"maxwidth 219":      {MaxWidth: "219"},
		"maxwidth 551":      {MaxWidth: "551"},
		"maxwidth word":     {MaxWidth: "abc"},
		"maxwidth sign":     {MaxWidth: "+300"},
		"maxwidth leading0": {MaxWidth: "0300"},
	}
	for name, o := range cases {
		f := &synPageFake{status: 200, body: oembedReply}
		_, err := NewSessionWithClient(f, "pinned").TweetOEmbed("12", o)
		if !errors.Is(err, ErrBadInput) || len(f.urls) != 0 {
			t.Errorf("%s: err %v after %d requests; want ErrBadInput and no request", name, err, len(f.urls))
		}
	}
}

// TestTweetOEmbedSendsWidthBounds checks the two ends of x.com's width range
// are sent as given.
func TestTweetOEmbedSendsWidthBounds(t *testing.T) {
	for _, w := range []string{"220", "550"} {
		f := &synPageFake{status: 200, body: oembedReply}
		if _, err := NewSessionWithClient(f, "pinned").TweetOEmbed("12", OEmbedOptions{MaxWidth: w}); err != nil {
			t.Fatalf("maxwidth %s: %v", w, err)
		}
		if got := oembedQuery(t, f).Get("maxwidth"); got != w {
			t.Errorf("maxwidth sent %q; want %q", got, w)
		}
	}
}

// TestTweetOEmbedErrors checks x.com's answers that carry no embed: 404 means
// x.com has no tweet to embed, another error status keeps its status, and a
// 200 without html is an error. x.com's HTML page never reaches the message.
func TestTweetOEmbedErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		check  func(error) bool
	}{
		{"unknown tweet", 404, oembedNotFoundPage, func(err error) bool { return errors.Is(err, ErrNotFound) }},
		{"forbidden", 403, oembedNotFoundPage, upstreamWith(403)},
		{"rate limited", 429, oembedNotFoundPage, upstreamWith(429)},
		{"no html", 200, `{"url":"https://twitter.com/example_user/status/12","html":""}`, func(err error) bool { return err != nil }},
	}
	for _, tc := range cases {
		f := &synPageFake{status: tc.status, body: tc.body}
		e, err := NewSessionWithClient(f, "pinned").TweetOEmbed("12", OEmbedOptions{})
		if e != nil || !tc.check(err) {
			t.Errorf("%s: reply %+v err %v; want no reply and the expected error", tc.name, e, err)
		}
		if err != nil && strings.Contains(err.Error(), "<") {
			t.Errorf("%s: message %q carries x.com's page", tc.name, err)
		}
	}
}

// upstreamWith matches an UpstreamError with status.
func upstreamWith(status int) func(error) bool {
	return func(err error) bool {
		up, ok := errors.AsType[*UpstreamError](err)
		return ok && up.Status == status
	}
}
