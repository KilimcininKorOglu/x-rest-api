package xapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// labelPayload wraps one user node carrying label as the raw JSON of its
// parody_commentary_fan_label, as a UserByScreenName reply. An empty label
// leaves the key out.
func labelPayload(label string) string {
	node := `"__typename":"User","rest_id":"101","core":{"screen_name":"alice","name":"Alice"}`
	if label != "" {
		node += `,"parody_commentary_fan_label":` + label
	}
	return `{"data":{"user":{"result":{` + node + `}}}}`
}

// TestParseUserLabel covers parody_commentary_fan_label as x.com sends it on a
// user node (measured live on profiles and people search): the text None,
// Parody, Commentary or Fan. None, a missing or null key, and a value that is
// not text read as empty; any other text is kept as sent.
func TestParseUserLabel(t *testing.T) {
	cases := []struct{ name, raw, want string }{
		{"parody", `"Parody"`, "Parody"},
		{"commentary", `"Commentary"`, "Commentary"},
		{"fan", `"Fan"`, "Fan"},
		{"none", `"None"`, ""},
		{"missing", "", ""},
		{"null", "null", ""},
		{"not text", `1`, ""},
		{"unknown text", `"Satire"`, "Satire"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := parseUserByScreenName(decode(t, labelPayload(c.raw)))
			if u == nil {
				t.Fatal("parseUserByScreenName returned nil")
			}
			checkFields(t, []fieldCheck{{"ParodyCommentaryFanLabel", u.ParodyCommentaryFanLabel, c.want}})
		})
	}
}

// TestUserLabelJSON checks the key is written for a labelled account and left
// out for an account x.com marks None.
func TestUserLabelJSON(t *testing.T) {
	const key = `"parody_commentary_fan_label":`
	for _, c := range []struct {
		raw     string
		present bool
	}{{`"Parody"`, true}, {`"None"`, false}} {
		t.Run(c.raw, func(t *testing.T) {
			u := parseUserByScreenName(decode(t, labelPayload(c.raw)))
			if u == nil {
				t.Fatal("parseUserByScreenName returned nil")
			}
			b, err := json.Marshal(u)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if strings.Contains(string(b), key) != c.present {
				t.Errorf("%s present=%v, want %v in %s", key, !c.present, c.present, b)
			}
		})
	}
}
