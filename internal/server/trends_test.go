package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestTrendsSendExploreTimelineIDs checks each trend category sends the
// timeline id x.com's ExplorePage reply lists for that tab
// (explore_page.body.timelines[].timeline.id), base64 padding included. x.com
// answers an id without its padding with "Internal server error" and no data.
func TestTrendsSendExploreTimelineIDs(t *testing.T) {
	cases := []struct{ query, want string }{
		{"", "VGltZWxpbmU6DAC2CwABAAAACHRyZW5kaW5nAAA="},
		{"trending", "VGltZWxpbmU6DAC2CwABAAAACHRyZW5kaW5nAAA="},
		{"news", "VGltZWxpbmU6DAC2CwABAAAABG5ld3MAAA=="},
		{"sport", "VGltZWxpbmU6DAC2CwABAAAABnNwb3J0cwAA"},
		{"entertainment", "VGltZWxpbmU6DAC2CwABAAAADWVudGVydGFpbm1lbnQAAA=="},
		{"VGltZWxpbmU6Example", "VGltZWxpbmU6Example"},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		s := rawServer(t, rec)
		url := "/v1/trends?category=" + tc.query
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("X-Account", "alice")
		w := httptest.NewRecorder()
		s.trends(w, req)
		checkRawReply(t, url, w, rec, "GenericTimelineById", map[string]any{"timelineId": tc.want})
	}
}
