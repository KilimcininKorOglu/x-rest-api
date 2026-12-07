package xapi

import (
	"strings"
	"testing"
)

// TestTranslateTweetRefusesNonNumericID checks an id that is empty or carries
// path or column syntax is refused before any request: the zero XClient has no
// session, so reaching the request would panic instead of returning an error.
func TestTranslateTweetRefusesNonNumericID(t *testing.T) {
	for _, id := range []string{"", "12a", "1,destinationLanguage=Some(de)", "../1", "1/translation", "-1", "1 "} {
		c := &XClient{}
		got, err := c.TranslateTweet(id)
		if err == nil || !strings.Contains(err.Error(), "must be numeric") {
			t.Errorf("id %q: err %v, want a must-be-numeric refusal", id, err)
		}
		if got != nil {
			t.Errorf("id %q: got %+v, want nil", id, got)
		}
	}
}
