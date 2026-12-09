package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// TestTrendsSendExploreTimelineIDs checks each trend category sends the
// timeline id x.com's ExplorePage reply lists for that tab
// (explore_page.body.timelines[].timeline.id), base64 padding included. x.com
// answers an id without its padding with "Internal server error" and no data.
// The bare /v1/trends is the trending category; any other {category} is sent
// as a literal timeline id.
func TestTrendsSendExploreTimelineIDs(t *testing.T) {
	cases := []struct{ path, want string }{
		{"/v1/trends", "VGltZWxpbmU6DAC2CwABAAAACHRyZW5kaW5nAAA="},
		{"/v1/trends/categories/trending", "VGltZWxpbmU6DAC2CwABAAAACHRyZW5kaW5nAAA="},
		{"/v1/trends/categories/news", "VGltZWxpbmU6DAC2CwABAAAABG5ld3MAAA=="},
		{"/v1/trends/categories/sport", "VGltZWxpbmU6DAC2CwABAAAABnNwb3J0cwAA"},
		{"/v1/trends/categories/entertainment", "VGltZWxpbmU6DAC2CwABAAAADWVudGVydGFpbm1lbnQAAA=="},
		{"/v1/trends/categories/VGltZWxpbmU6Example", "VGltZWxpbmU6Example"},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		w := serveTrendRows(t, rec, tc.path)
		checkRawReply(t, tc.path, w, rec, "GenericTimelineById", map[string]any{"timelineId": tc.want})
	}
}

// serveTrendRows sends target, pinned to alice, through a router holding the
// two /v1/trends rows taken from v1Routes.
func serveTrendRows(t *testing.T, rec *opRecorder, target string) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	for _, rt := range rawServer(t, rec).v1Routes() {
		if rt.Path == "/v1/trends" || rt.Path == "/v1/trends/categories/{category}" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, apiReq(http.MethodGet, target, "X-Account", "alice"))
	return w
}
