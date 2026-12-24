package openapi

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestAccountlessRouteHasNoXAccount checks that a route which reads with no
// account does not document the X-Account header, which would pin nothing,
// while an ordinary route keeps it and both keep their path parameter.
func TestAccountlessRouteHasNoXAccount(t *testing.T) {
	doc := Build("t", "d", "v", "https://example.com", nil, []Route{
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

// TestSuccessListsProducedMedia checks the success response documents one
// content entry per media type the route produces, text bodies for CSV and
// RSS, and the X-Next-Cursor header only on a paged read; a route that names
// no media type documents JSON alone.
func TestSuccessListsProducedMedia(t *testing.T) {
	doc := Build("t", "d", "v", "https://example.com", nil, []Route{
		{Method: "GET", Path: "/v1/list", Response: []struct{ A string }{}, NextCursor: true,
			Produces: []string{"application/json", MediaRaw, MediaCSV, MediaRSS}},
		{Method: "GET", Path: "/v1/one"},
	})
	checkListSuccess(t, successOf(t, doc, "/v1/list"))
	one := successOf(t, doc, "/v1/one")
	if c, ok := one["content"].(map[string]any); !ok || len(c) != 1 || c["application/json"] == nil {
		t.Errorf("one content %v; want application/json only", one["content"])
	}
	if one["headers"] != nil {
		t.Errorf("one headers %v; want none", one["headers"])
	}
}

// TestNextCursorFieldIsDocumented checks the JSON body of a paged read documents
// the next_cursor string the server adds beside data. The raw body, whose cursor
// stays inside x.com's reply, and a read without pages do not have it.
func TestNextCursorFieldIsDocumented(t *testing.T) {
	doc := Build("t", "d", "v", "https://example.com", nil, []Route{
		{Method: "GET", Path: "/v1/list", NextCursor: true, Produces: []string{"application/json", MediaRaw}},
		{Method: "GET", Path: "/v1/one"},
	})
	for _, c := range []struct{ path, media, want string }{
		{"/v1/list", "application/json", "string"},
		{"/v1/list", MediaRaw, ""},
		{"/v1/one", "application/json", ""},
	} {
		if got := bodyFieldType(t, successOf(t, doc, c.path), c.media, "next_cursor"); got != c.want {
			t.Errorf("%s %s: next_cursor type %q, want %q", c.path, c.media, got, c.want)
		}
	}
}

// bodyFieldType returns the documented type of a top-level field of the response
// body in media, "" when the field is not documented.
func bodyFieldType(t *testing.T, resp map[string]any, media, field string) string {
	t.Helper()
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("encode response: %v", err)
	}
	var r struct {
		Content map[string]struct {
			Schema struct {
				Properties map[string]struct {
					Type string `json:"type"`
				} `json:"properties"`
			} `json:"schema"`
		} `json:"content"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(r.Content[media].Schema.Properties) == 0 {
		t.Fatalf("no %s body in %s", media, b)
	}
	return r.Content[media].Schema.Properties[field].Type
}

// checkListSuccess checks the paged list's success response: four media
// types, string bodies for CSV and RSS, and the X-Next-Cursor header.
func checkListSuccess(t *testing.T, list map[string]any) {
	t.Helper()
	content, ok := list["content"].(map[string]any)
	if !ok || len(content) != 4 {
		t.Fatalf("list content %v; want four media types", list["content"])
	}
	for _, m := range []string{MediaCSV, MediaRSS} {
		checkTextBody(t, content, m)
	}
	if _, ok := content[MediaRaw]; !ok {
		t.Errorf("list content has no raw type: %v", content)
	}
	if headers, ok := list["headers"].(map[string]any); !ok || headers["X-Next-Cursor"] == nil {
		t.Errorf("list headers %v; want X-Next-Cursor", list["headers"])
	}
}

// checkTextBody checks content documents media m with a string body.
func checkTextBody(t *testing.T, content map[string]any, m string) {
	t.Helper()
	entry, ok := content[m].(map[string]any)
	if !ok {
		t.Fatalf("content has no %s: %v", m, content)
	}
	if schema, ok := entry["schema"].(map[string]any); !ok || schema["type"] != "string" {
		t.Errorf("%s schema %v; want a string body", m, entry["schema"])
	}
}

// successOf returns the 200 response of the GET operation at path.
func successOf(t *testing.T, doc map[string]any, path string) map[string]any {
	t.Helper()
	rs, ok := getOp(t, doc, path)["responses"].(map[string]any)
	if !ok {
		t.Fatalf("%s: no responses", path)
	}
	ok200, ok := rs["200"].(map[string]any)
	if !ok {
		t.Fatalf("%s: no 200 response in %v", path, rs)
	}
	return ok200
}

// getOp returns the GET operation at path.
func getOp(t *testing.T, doc map[string]any, path string) map[string]any {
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
	return op
}

func paramNames(t *testing.T, doc map[string]any, path string) []string {
	t.Helper()
	op := getOp(t, doc, path)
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
