package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestOpenAPISpec builds the real /v1 spec from the route table and asserts its
// shape offline (no network). It guards the data-wrapped responses, the shared
// Error component, the response schema components, and per-op bearer security.
func TestOpenAPISpec(t *testing.T) {
	s := &Server{}
	routes := s.v1Routes()
	if err := s.buildSpec(routes); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(s.spec, &doc); err != nil {
		t.Fatalf("spec is not valid JSON: %v", err)
	}
	if doc["openapi"] != "3.0.3" {
		t.Errorf("openapi version = %v, want 3.0.3", doc["openapi"])
	}
	assertDescription(t, doc, "Authorization: Bearer", `{"data": ...}`, `{"error": {"code": ..., "message": ...}}`, "X-Request-Id")

	paths, ok := doc["paths"].(map[string]any)
	if !ok || len(paths) == 0 {
		t.Fatalf("paths missing or empty")
	}

	if ops := assertOperations(t, paths); ops != len(routes) {
		t.Errorf("operation count = %d, want %d", ops, len(routes))
	}
	assertComponents(t, doc)
}

// assertDescription checks the introduction names each of wants (the auth
// header and the response envelope), which a reader of the reference needs
// before any operation.
func assertDescription(t *testing.T, doc map[string]any, wants ...string) {
	t.Helper()
	info, ok := doc["info"].(map[string]any)
	if !ok {
		t.Fatalf("info missing or wrong type: %T", doc["info"])
	}
	desc, ok := info["description"].(string)
	if !ok {
		t.Fatalf("info.description missing or wrong type: %T", info["description"])
	}
	for _, want := range wants {
		if !strings.Contains(desc, want) {
			t.Errorf("info.description %q does not mention %q", desc, want)
		}
	}
}

// TestMarshalSpecReturnsError checks a document that cannot be encoded is an
// error, not a stub spec: an empty document served at /openapi.json would hide
// the failure from every client.
func TestMarshalSpecReturnsError(t *testing.T) {
	b, err := marshalSpec(map[string]any{"openapi": "3.0.3", "bad": make(chan int)})
	if err == nil {
		t.Fatalf("marshalSpec returned %q and no error, want an error", b)
	}
	if b != nil {
		t.Errorf("marshalSpec returned %q with the error, want nil", b)
	}
}

// assertOperations checks that every operation is secured and data-wrapped, and
// returns how many the document declares, which must equal the route count.
func assertOperations(t *testing.T, paths map[string]any) int {
	t.Helper()
	ops := 0
	for path, raw := range paths {
		item := raw.(map[string]any)
		for method, rawOp := range item {
			ops++
			op := rawOp.(map[string]any)
			if _, ok := op["security"]; !ok {
				t.Errorf("%s %s: missing security (bearerAuth)", method, path)
			}
			assertDataWrapped(t, method, path, op)
		}
	}
	return ops
}

// assertComponents checks the shared schemas and the bearer security scheme.
func assertComponents(t *testing.T, doc map[string]any) {
	t.Helper()
	comps := doc["components"].(map[string]any)
	schemas := comps["schemas"].(map[string]any)
	for _, name := range []string{"Tweet", "XUser", "TweetThread", "Error"} {
		if _, ok := schemas[name]; !ok {
			t.Errorf("components.schemas missing %q", name)
		}
	}
	ss := comps["securitySchemes"].(map[string]any)
	if _, ok := ss["bearerAuth"]; !ok {
		t.Errorf("securitySchemes missing bearerAuth")
	}
}

// assertDataWrapped verifies the success response's JSON schema wraps the payload
// under a "data" property.
func assertDataWrapped(t *testing.T, method, path string, op map[string]any) {
	t.Helper()
	resps := op["responses"].(map[string]any)
	for code, rawResp := range resps {
		if code == "default" {
			continue
		}
		schema := rawResp.(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Errorf("%s %s [%s]: success schema has no properties", method, path, code)
			return
		}
		if _, ok := props["data"]; !ok {
			t.Errorf("%s %s [%s]: success schema missing data wrapper", method, path, code)
		}
	}
}
