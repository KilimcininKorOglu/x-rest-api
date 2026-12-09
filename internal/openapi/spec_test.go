package openapi

import (
	"slices"
	"testing"
)

// TestAccountlessRouteHasNoXAccount checks that a route which reads with no
// account does not document the X-Account header, which would pin nothing,
// while an ordinary route keeps it and both keep their path parameter.
func TestAccountlessRouteHasNoXAccount(t *testing.T) {
	doc := Build("t", "d", "v", "https://example.com", []Route{
		{Method: "GET", Path: "/v1/open/{id}", Accountless: true},
		{Method: "GET", Path: "/v1/pooled/{id}"},
	})
	open := paramNames(t, doc, "/v1/open/{id}")
	if slices.Contains(open, "X-Account") || !slices.Contains(open, "id") {
		t.Errorf("accountless route params %v, want id and no X-Account", open)
	}
	pooled := paramNames(t, doc, "/v1/pooled/{id}")
	if !slices.Contains(pooled, "X-Account") || !slices.Contains(pooled, "id") {
		t.Errorf("pooled route params %v, want id and X-Account", pooled)
	}
}

func paramNames(t *testing.T, doc map[string]any, path string) []string {
	t.Helper()
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatalf("paths is %T", doc["paths"])
	}
	item, ok := paths[path].(map[string]any)
	if !ok {
		t.Fatalf("%s: no path item", path)
	}
	op, ok := item["get"].(map[string]any)
	if !ok {
		t.Fatalf("%s: no get operation", path)
	}
	params, ok := op["parameters"].([]map[string]any)
	if !ok {
		t.Fatalf("%s: parameters is %T", path, op["parameters"])
	}
	var names []string
	for _, p := range params {
		name, ok := p["name"].(string)
		if !ok {
			t.Fatalf("%s: parameter name is %T", path, p["name"])
		}
		names = append(names, name)
	}
	return names
}
