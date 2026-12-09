package xapi

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// TestFolderNameFollowsTheWebClient checks the name rule of the web client's
// folder inputs: the name is trimmed, blank is refused and the limit is 25
// UTF-16 code units, so an emoji outside the Basic Multilingual Plane counts 2.
func TestFolderNameFollowsTheWebClient(t *testing.T) {
	ok := map[string]string{
		"  Reading  ":                          "Reading",
		strings.Repeat("a", 25):                strings.Repeat("a", 25),
		strings.Repeat("😀", 12) + "a":          strings.Repeat("😀", 12) + "a",
		" " + strings.Repeat("ç", 25) + "\t\n": strings.Repeat("ç", 25),
	}
	for in, want := range ok {
		got, err := FolderName(in)
		if err != nil || got != want {
			t.Errorf("FolderName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "   ", "\t\n", strings.Repeat("a", 26), strings.Repeat("😀", 13), "ab\xff"} {
		if _, err := FolderName(in); !errors.Is(err, ErrBadInput) {
			t.Errorf("FolderName(%q) error = %v, want ErrBadInput", in, err)
		}
	}
}

// TestFolderWritesCheckInputBeforeRequest checks no folder op reaches x.com
// with an id x.com cannot parse or a name the web client refuses.
func TestFolderWritesCheckInputBeforeRequest(t *testing.T) {
	calls := map[string]func(c *XClient) error{
		"create blank":     func(c *XClient) error { return second(c.CreateBookmarkFolder(" ")) },
		"edit bad id":      func(c *XClient) error { return second(c.EditBookmarkFolder("abc", "x")) },
		"edit long id":     func(c *XClient) error { return second(c.EditBookmarkFolder("9223372036854775808", "x")) },
		"edit long name":   func(c *XClient) error { return second(c.EditBookmarkFolder("40", strings.Repeat("a", 26))) },
		"delete bad id":    func(c *XClient) error { return c.DeleteBookmarkFolder("-5") },
		"add bad folder":   func(c *XClient) error { return c.AddTweetToBookmarkFolder("4a", "20") },
		"add bad tweet":    func(c *XClient) error { return c.AddTweetToBookmarkFolder("40", "abc") },
		"remove bad tweet": func(c *XClient) error { return c.RemoveTweetFromBookmarkFolder("40", "") },
	}
	for label, call := range calls {
		fake := &altClient{status: http.StatusOK, body: `{"data":{}}`}
		if err := call(altXClient(fake)); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: error %v, want ErrBadInput", label, err)
		}
		if len(fake.reqs) != 0 {
			t.Errorf("%s: %d requests, want none", label, len(fake.reqs))
		}
	}
}

// second returns the error of a call that also returns a folder, and fails
// when a folder comes back with an error.
func second(f *BookmarkFolder, err error) error {
	if f != nil && err != nil {
		return errors.New("folder returned with an error")
	}
	return err
}

// TestFolderWritesNeedTheirResult checks a reply without the result the web
// client checks for is a failure: a folder object with an id for create and
// edit, "Done" for the other ops.
func TestFolderWritesNeedTheirResult(t *testing.T) {
	for _, body := range []string{`{"data":{}}`, `{"data":{"bookmark_collection_delete":"Failed","bookmark_collection_tweet_put":"","bookmark_collection_create":{"name":"x"}}}`} {
		calls := map[string]func(c *XClient) error{
			"create": func(c *XClient) error { return second(c.CreateBookmarkFolder("x")) },
			"edit":   func(c *XClient) error { return second(c.EditBookmarkFolder("40", "x")) },
			"delete": func(c *XClient) error { return c.DeleteBookmarkFolder("40") },
			"add":    func(c *XClient) error { return c.AddTweetToBookmarkFolder("40", "20") },
			"remove": func(c *XClient) error { return c.RemoveTweetFromBookmarkFolder("40", "20") },
		}
		for label, call := range calls {
			if err := call(altXClient(&altClient{status: http.StatusOK, body: body})); err == nil {
				t.Errorf("%s with %s: no error, want a failure", label, body)
			}
		}
	}
}
