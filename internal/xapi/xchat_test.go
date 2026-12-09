package xapi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// xchatEntry builds one user_results_by_rest_ids entry in the shape measured
// on x.com; result is the raw JSON of its result, or "" for an entry without
// one.
func xchatEntry(id, result string) string {
	if result == "" {
		return `{"__typename":"UserResults","rest_id":"` + id + `"}`
	}
	return `{"__typename":"UserResults","rest_id":"` + id + `","result":` + result + `}`
}

// xchatKey is one key entry with synthetic key material.
const xchatKey = `{"__typename":"PublicKeyWithTokenMap","public_key_with_metadata":{"__typename":"XChatPublicKeyWithMetadata",` +
	`"public_key":{"__typename":"XChatPublicKey","public_key":"FAKE-PUBLIC-KEY","signing_public_key":"FAKE-SIGNING-KEY",` +
	`"identity_public_key_signature":"FAKE-SIGNATURE"},"version":"1"}}`

// xchatUserJSON is a User result with the four permission flags and keys key
// entries.
func xchatUserJSON(canDM, onXChat, blocking, premium string, keys int) string {
	list := ""
	for i := range keys {
		if i > 0 {
			list += ","
		}
		list += xchatKey
	}
	return `{"__typename":"User","chat_permissions":{"__typename":"UserDMPermissions","can_dm":` + canDM +
		`,"can_dm_on_xchat":` + onXChat + `,"dm_blocking":` + blocking + `,"passes_premium_check":` + premium +
		`},"get_public_keys":{"__typename":"GetPublicKeysResult","is_managed_pin_user":false,"registration_method":"CustomPin",` +
		`"public_keys_with_token_map":[` + list + `]}}`
}

func xchatPayload(t *testing.T, entries ...string) map[string]any {
	t.Helper()
	raw := `{"data":{"user_results_by_rest_ids":[`
	for i, e := range entries {
		if i > 0 {
			raw += ","
		}
		raw += e
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw+`]}}`), &payload); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return payload
}

// TestParseXChatStatusPicksTheAskedUser checks the parser reads the entry
// whose rest_id is the asked id, wherever it sits, and counts its keys.
func TestParseXChatStatusPicksTheAskedUser(t *testing.T) {
	payload := xchatPayload(t,
		xchatEntry("7", xchatUserJSON("true", "false", "false", "false", 0)),
		xchatEntry("12", xchatUserJSON("false", "true", "true", "true", 2)))
	cases := map[string]XChatStatus{
		"7":  {UserID: "7", CanDM: true},
		"12": {UserID: "12", HasKeys: true, KeyCount: 2, CanDMOnXChat: true, DMBlocking: true, PassesPremiumCheck: true},
	}
	for id, want := range cases {
		got, err := parseXChatStatus(payload, id)
		if err != nil || *got != want {
			t.Errorf("user %s: %+v, %v; want %+v", id, got, err, want)
		}
	}
}

// TestParseXChatStatusRefusesOtherShapes checks every reply that does not
// describe the asked user is an error, never a status with every flag off.
// Measured: an id x.com has no user for gets an entry with no result, which
// is ErrUserNotFound; the other shapes are errors of their own.
func TestParseXChatStatusRefusesOtherShapes(t *testing.T) {
	full := xchatUserJSON("true", "true", "false", "true", 1)
	cases := []struct {
		name     string
		entries  []string
		notFound bool
	}{
		{"no result", []string{xchatEntry("12", "")}, true},
		{"no entry", nil, false},
		{"other user only", []string{xchatEntry("7", full)}, false},
		{"not a User", []string{xchatEntry("12", strings.Replace(full, `"User"`, `"UserUnavailable"`, 1))}, false},
		{"no permissions", []string{xchatEntry("12", `{"__typename":"User","get_public_keys":{"public_keys_with_token_map":[]}}`)}, false},
		{"no key list", []string{xchatEntry("12", `{"__typename":"User","chat_permissions":{"can_dm":true,"can_dm_on_xchat":true,"dm_blocking":false,"passes_premium_check":true},"get_public_keys":{}}`)}, false},
		{"flag missing", []string{xchatEntry("12", `{"__typename":"User","chat_permissions":{"can_dm":true,"can_dm_on_xchat":true,"passes_premium_check":true},"get_public_keys":{"public_keys_with_token_map":[]}}`)}, false},
	}
	for _, tc := range cases {
		got, err := parseXChatStatus(xchatPayload(t, tc.entries...), "12")
		if err == nil {
			t.Errorf("%s: %+v, want an error", tc.name, got)
			continue
		}
		if errors.Is(err, ErrUserNotFound) != tc.notFound {
			t.Errorf("%s: %v; ErrUserNotFound should be %v", tc.name, err, tc.notFound)
		}
	}
}
