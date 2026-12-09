package admin

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// The Feeds page shows what an operator needs to judge a feed (its kind, what
// it reads, the key that owns it) and never the stored hash of its address.

// TestFeedsPageListsFeedsWithoutTheirAddress checks the seeded feed's kind,
// target and key appear, and its stored hash does not.
func TestFeedsPageListsFeedsWithoutTheirAddress(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	rec := get(h, "/feeds", &http.Cookie{Name: sessionCookie, Value: sessionA}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{">user ", "example_user", "reader"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, seededFeedHash) {
		t.Error("page shows the stored hash of the feed's address")
	}
}

// TestFeedDeleteFromPanel checks a panel delete with the session's token
// removes the feed, and one without it leaves the feed in place.
func TestFeedDeleteFromPanel(t *testing.T) {
	st := seededStore(t)
	h := New(st, nil, nil, nil)
	feeds, err := st.ListFeeds()
	if err != nil || len(feeds) != 1 {
		t.Fatalf("ListFeeds = %v, %v; want the seeded feed", feeds, err)
	}
	path := "/feeds/" + strconv.FormatInt(feeds[0].ID, 10) + "/delete"
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}

	if rec := post(h, path, url.Values{}, cookie); rec.Code != http.StatusForbidden {
		t.Errorf("delete without a token: status %d, want %d", rec.Code, http.StatusForbidden)
	}
	if left, err := st.ListFeeds(); err != nil || len(left) != 1 {
		t.Fatalf("after the refused delete: feeds %v, %v; want the seeded feed", left, err)
	}

	if rec := post(h, path, url.Values{"csrf": {sessionCSRF(sessionA)}}, cookie); rec.Code != http.StatusFound {
		t.Errorf("delete: status %d, want %d", rec.Code, http.StatusFound)
	}
	if left, err := st.ListFeeds(); err != nil || len(left) != 0 {
		t.Errorf("after the delete: feeds %v, %v; want none", left, err)
	}
}
