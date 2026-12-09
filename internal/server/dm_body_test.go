package server

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// specDoc is the part of the served OpenAPI document that names each
// operation's JSON request body schema.
type specDoc struct {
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

// bodyFields returns the sorted field names of the documented JSON body of
// method on path; none when the operation documents no body.
func (d specDoc) bodyFields(path, method string) []string {
	ref := d.Paths[path][method].RequestBody.Content["application/json"].Schema.Ref
	var got []string
	for name := range d.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")].Properties {
		got = append(got, name)
	}
	sort.Strings(got)
	return got
}

// TestDMSendRoutesDocumentTheTextBody checks both DM send routes document the
// {"text"} body their handler refuses to go without; a route that documents no
// body tells a caller to send none and get 400.
func TestDMSendRoutesDocumentTheTextBody(t *testing.T) {
	s := &Server{}
	if err := s.buildSpec(s.v1Routes()); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}
	var doc specDoc
	if err := json.Unmarshal(s.spec, &doc); err != nil {
		t.Fatalf("decode spec: %v", err)
	}
	for _, path := range []string{"/v1/dm/conversations/{conversationId}/messages", "/v1/dm/users/{userId}/messages"} {
		if got := doc.bodyFields(path, "post"); !reflect.DeepEqual(got, []string{"text"}) {
			t.Errorf("POST %s body fields %v, want [text]", path, got)
		}
	}
}
