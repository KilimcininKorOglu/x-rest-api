package xapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// profPayload wraps one user node carrying prof as its professional object, as
// a UserByScreenName reply. An empty prof leaves the key out.
func profPayload(prof string) string {
	node := `"__typename":"User","rest_id":"101","core":{"screen_name":"alice","name":"Alice"}`
	if prof != "" {
		node += `,"professional":` + prof
	}
	return `{"data":{"user":{"result":{` + node + `}}}}`
}

// TestParseUserProfessional covers the professional object as x.com sends it on
// a user node (measured live on profiles, follower and following lists,
// UsersByRestIds and people search): {rest_id, professional_type, category:
// [{id, name, icon_name}]}, null on a personal account. Only the first
// category is kept. A value of the wrong JSON type reads as empty; the id is
// read through asInt like every other count, so a digit string still parses.
func TestParseUserProfessional(t *testing.T) {
	cases := []struct {
		name     string
		prof     string
		kind     string
		category string
		id       int
	}{
		{"business with category",
			`{"rest_id":"9","professional_type":"Business","category":[{"icon_name":"IconBriefcaseStroke","id":42,"name":"Example Goods"}]}`,
			"Business", "Example Goods", 42},
		{"creator without category", `{"rest_id":"9","professional_type":"Creator","category":[]}`, "Creator", "", 0},
		{"null", "null", "", "", 0},
		{"missing", "", "", "", 0},
		{"first of two categories",
			`{"professional_type":"Business","category":[{"id":7,"name":"First"},{"id":8,"name":"Second"}]}`,
			"Business", "First", 7},
		{"id as digit string", `{"professional_type":"Business","category":[{"id":"42","name":"Example Goods"}]}`,
			"Business", "Example Goods", 42},
		{"wrong types", `{"professional_type":5,"category":[{"id":true,"name":3}]}`, "", "", 0},
		{"category not a list", `{"professional_type":"Creator","category":{"id":7,"name":"First"}}`, "Creator", "", 0},
		{"category entry not an object", `{"professional_type":"Creator","category":["First"]}`, "Creator", "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := parseUserByScreenName(decode(t, profPayload(c.prof)))
			if u == nil {
				t.Fatal("parseUserByScreenName returned nil")
			}
			checkFields(t, []fieldCheck{
				{"ProfessionalType", u.ProfessionalType, c.kind},
				{"ProfessionalCategory", u.ProfessionalCategory, c.category},
				{"ProfessionalCategoryID", u.ProfessionalCategoryID, c.id},
			})
		})
	}
}

// TestUserProfessionalJSON checks the three keys are written for a professional
// account and left out for a personal one.
func TestUserProfessionalJSON(t *testing.T) {
	keys := []string{`"professional_type":`, `"professional_category":`, `"professional_category_id":`}
	cases := []struct {
		name    string
		prof    string
		present bool
	}{
		{"professional", `{"professional_type":"Business","category":[{"id":42,"name":"Example Goods"}]}`, true},
		{"personal", "null", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := parseUserByScreenName(decode(t, profPayload(c.prof)))
			if u == nil {
				t.Fatal("parseUserByScreenName returned nil")
			}
			b, err := json.Marshal(u)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			for _, k := range keys {
				if strings.Contains(string(b), k) != c.present {
					t.Errorf("%s present=%v, want %v in %s", k, !c.present, c.present, b)
				}
			}
		})
	}
}
