package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"x-rest-api/internal/xapi"
)

// TestEmptyListIsArray checks a read with no results answers "data":[] on both
// writers, while a missing single object stays null and a filled list keeps its
// items.
func TestEmptyListIsArray(t *testing.T) {
	var nilTweets []xapi.Tweet
	var nilTweet *xapi.Tweet
	cases := []struct {
		name string
		data any
		want string
	}{
		{"empty list", nilTweets, `{"data":[]}`},
		{"missing object", nilTweet, `{"data":null}`},
		{"no value", nil, `{"data":null}`},
		{"list", []string{"a"}, `{"data":["a"]}`},
	}
	for _, c := range cases {
		for name, write := range map[string]func(*httptest.ResponseRecorder){
			"writeData":       func(w *httptest.ResponseRecorder) { writeData(w, c.data) },
			"writeDataCursor": func(w *httptest.ResponseRecorder) { writeDataCursor(w, c.data, "") },
		} {
			w := httptest.NewRecorder()
			write(w)
			if got := strings.TrimSpace(w.Body.String()); got != c.want {
				t.Errorf("%s %s = %s, want %s", name, c.name, got, c.want)
			}
		}
	}
}
