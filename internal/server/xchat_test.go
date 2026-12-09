package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// xchatKeysReply is a GetPublicKeysQuery reply for user 12 with one key of
// synthetic key material, in the shape measured on x.com.
const xchatKeysReply = `{"data":{"user_results_by_rest_ids":[{"__typename":"UserResults","rest_id":"12","result":{` +
	`"__typename":"User","chat_permissions":{"can_dm":false,"can_dm_on_xchat":false,"dm_blocking":false,"passes_premium_check":true},` +
	`"get_public_keys":{"is_managed_pin_user":false,"registration_method":"CustomPin","public_keys_with_token_map":[{` +
	`"public_key_with_metadata":{"public_key":{"public_key":"FAKE-PUBLIC-KEY","signing_public_key":"FAKE-SIGNING-KEY",` +
	`"identity_public_key_signature":"FAKE-SIGNATURE"},"version":"1"},"token_map":{"key":"FAKE-TOKEN"}}]}}}]}}`

// serveXChat sends one GET with hdr through a router that holds the XChat row of
// v1Routes, with rec standing in for x.com.
func serveXChat(t *testing.T, rec *opRecorder, url string, hdr ...string) (*Server, *httptest.ResponseRecorder) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/users/{handle}/xchat" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, apiReq(http.MethodGet, url, hdr...))
	return s, w
}

// TestXChatRouteHasNoRawForm checks the route refuses the raw media type with
// 406 before any request: x.com's reply holds key material that must not
// leave the server.
func TestXChatRouteHasNoRawForm(t *testing.T) {
	rec := &opRecorder{t: t, byOp: map[string]string{"GetPublicKeysQuery": xchatKeysReply}}
	s, w := serveXChat(t, rec, "/v1/users/12/xchat", "Accept", mediaRaw)
	if w.Code != http.StatusNotAcceptable || len(rec.ops) != 0 || strings.Contains(w.Body.String(), "FAKE-") {
		t.Errorf("status %d after %v, body %s; want 406 with no request", w.Code, rec.ops, w.Body)
	}
	checkAccountUntouched(t, s)
}

// TestXChatRouteReadsStatus checks the route resolves a handle, asks x.com for
// that one id with no juicebox tokens, and answers counts and flags only: no
// key, signature, token or PIN field leaves the server.
func TestXChatRouteReadsStatus(t *testing.T) {
	for _, url := range []string{"/v1/users/alice/xchat", "/v1/users/12/xchat"} {
		rec := &opRecorder{t: t, byOp: map[string]string{"GetPublicKeysQuery": xchatKeysReply}}
		_, w := serveXChat(t, rec, url)
		last := len(rec.ops) - 1
		if w.Code != http.StatusOK || last < 0 || rec.ops[last] != "GetPublicKeysQuery" {
			t.Fatalf("%s: status %d ops %v body %s; want 200 after GetPublicKeysQuery", url, w.Code, rec.ops, w.Body)
		}
		if want := map[string]any{"ids": []any{"12"}, "include_juicebox_tokens": false}; !reflect.DeepEqual(rec.vars[last], want) {
			t.Errorf("%s: variables %v; want %v", url, rec.vars[last], want)
		}
		for _, secret := range []string{"FAKE-", "CustomPin", "managed_pin"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Errorf("%s: body holds %q: %s", url, secret, w.Body)
			}
		}
		var body struct{ Data xapi.XChatStatus }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode: %v", url, err)
		}
		if want := (xapi.XChatStatus{UserID: "12", HasKeys: true, KeyCount: 1, PassesPremiumCheck: true}); body.Data != want {
			t.Errorf("%s: data %+v; want %+v", url, body.Data, want)
		}
	}
}

// TestXChatRouteRefusals checks an id past int64 is a 400 before any request
// (x.com answers an id it cannot parse with 200 and a parse error, measured),
// and a user x.com has no result for is a 404. Neither locks or disables the
// account.
func TestXChatRouteRefusals(t *testing.T) {
	rec := &opRecorder{t: t}
	s, w := serveXChat(t, rec, "/v1/users/99999999999999999999/xchat")
	if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
		t.Errorf("past int64: status %d after %v; want 400 with no request", w.Code, rec.ops)
	}
	checkAccountUntouched(t, s)

	gone := `{"data":{"user_results_by_rest_ids":[{"__typename":"UserResults","rest_id":"12"}]}}`
	rec = &opRecorder{t: t, byOp: map[string]string{"GetPublicKeysQuery": gone}}
	s, w = serveXChat(t, rec, "/v1/users/12/xchat")
	if w.Code != http.StatusNotFound {
		t.Errorf("no result: status %d body %s; want 404", w.Code, w.Body)
	}
	checkAccountUntouched(t, s)
}
