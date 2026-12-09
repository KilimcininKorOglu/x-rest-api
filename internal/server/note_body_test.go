package server

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestNoteBodyDocumentsOnlyReadFields checks the documented body of POST
// /v1/tweets/long lists only the fields createNote passes to CreateNoteTweet (text
// and reply_to). A documented media_ids or quote_of would be dropped without
// an error, so a caller would post a note without the media or quote it sent.
func TestNoteBodyDocumentsOnlyReadFields(t *testing.T) {
	s := &Server{}
	if err := s.buildSpec(s.v1Routes()); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Content map[string]struct {
					Schema struct {
						Ref string `json:"$ref"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"requestBody"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(s.spec, &doc); err != nil {
		t.Fatalf("decode spec: %v", err)
	}
	ref := doc.Paths["/v1/tweets/long"]["post"].RequestBody.Content["application/json"].Schema.Ref
	var got []string
	for name := range doc.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")].Properties {
		got = append(got, name)
	}
	sort.Strings(got)
	if want := []string{"reply_to", "text"}; !reflect.DeepEqual(got, want) {
		t.Errorf("POST /v1/tweets/long body fields %v (schema %q), want %v", got, ref, want)
	}
}
