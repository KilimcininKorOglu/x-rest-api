package server

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
)

// TestMediaUploadBodyIsDocumented checks the API document describes the body
// POST /v1/media reads: a required multipart form with the file, which must be
// sent, and the optional alt_text, and no JSON form.
func TestMediaUploadBodyIsDocumented(t *testing.T) {
	s := &Server{}
	if err := s.buildSpec(s.v1Routes()); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}
	type field struct{ Type, Format string }
	var doc struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Required bool
				Content  map[string]struct {
					Schema struct {
						Type       string
						Required   []string
						Properties map[string]field
					}
				}
			}
		}
	}
	if err := json.Unmarshal(s.spec, &doc); err != nil {
		t.Fatalf("decode spec: %v", err)
	}
	body := doc.Paths["/v1/media"]["post"].RequestBody
	form, ok := body.Content["multipart/form-data"]
	if !ok || !body.Required || len(body.Content) != 1 {
		t.Fatalf("request body %+v; want a required multipart/form-data body only", body)
	}
	if form.Schema.Type != "object" || !slices.Equal(form.Schema.Required, []string{"file"}) {
		t.Errorf("form type %q, required %v; want an object that requires file", form.Schema.Type, form.Schema.Required)
	}
	want := map[string]field{"file": {"string", "binary"}, "alt_text": {"string", ""}}
	if !maps.Equal(form.Schema.Properties, want) {
		t.Errorf("fields %v; want %v", form.Schema.Properties, want)
	}
}
