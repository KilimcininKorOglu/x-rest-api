package openapi

import (
	"encoding/json"
	"reflect"
	"testing"
)

type nullChild struct {
	Name string `json:"name"`
}

// nullSample holds one field per case of the nullable rule.
type nullSample struct {
	Width    *int       `json:"width"`
	Label    *string    `json:"label,omitempty"`
	Flag     *bool      `json:"flag,omitzero"`
	Count    int        `json:"count"`
	Child    *nullChild `json:"child"`
	Untagged *string
}

// TestPointerWithoutOmitIsNullable checks the schema against what encoding/json
// writes for the zero value: a property written as null is nullable, an omitted
// or non-pointer one is not. OpenAPI 3.0.3 applies nullable only beside type in
// the same Schema Object and ignores fields beside $ref, so a $ref stays alone.
func TestPointerWithoutOmitIsNullable(t *testing.T) {
	written := zeroJSON(t)
	props := sampleProps(t)
	for name, want := range map[string]bool{"width": true, "Untagged": true, "label": false, "flag": false, "count": false} {
		if want != (written[name] == nil && hasKey(written, name)) {
			t.Fatalf("%s: encoding/json does not match the case this test expects; written %v", name, written)
		}
		if got := props[name]["nullable"] == true; got != want {
			t.Errorf("%s: nullable %v, want %v (node %v)", name, got, want, props[name])
		}
	}
	if !hasKey(written, "child") || written["child"] != nil {
		t.Fatalf("child: encoding/json should write null; written %v", written)
	}
	if want := map[string]any{"$ref": "#/components/schemas/nullChild"}; !reflect.DeepEqual(props["child"], want) {
		t.Errorf("child: node %v, want only %v", props["child"], want)
	}
}

// TestNullableLeavesComponentAlone checks that marking a pointer field does not
// change the shared component the field refers to.
func TestNullableLeavesComponentAlone(t *testing.T) {
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[nullSample]())
	if _, ok := reg.schemas["nullChild"]["nullable"]; ok {
		t.Errorf("component nullChild got nullable: %v", reg.schemas["nullChild"])
	}
}

// embedBase is embedded without a json name, so encoding/json promotes its
// fields; embedNamed is embedded with one, so it stays a nested object.
type embedBase struct {
	Q string `json:"q" doc:"The query."`
}

type embedNamed struct {
	Kind string `json:"kind"`
}

type embedSample struct {
	embedBase
	embedNamed `json:"named"`
	Product    string     `json:"product" doc:"Latest or Top."`
	Child      *nullChild `json:"child" doc:"Not shown beside a $ref."`
}

// TestSchemaFollowsEncodingJSON checks the body schema names exactly the keys
// encoding/json reads and writes, promoted embedded fields included, and that
// a doc tag becomes the description of a typed node only: OpenAPI 3.0.3
// ignores every field beside a $ref.
func TestSchemaFollowsEncodingJSON(t *testing.T) {
	b, err := json.Marshal(embedSample{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var written map[string]any
	if err := json.Unmarshal(b, &written); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[embedSample]())
	props, ok := reg.schemas["embedSample"]["properties"].(map[string]any)
	if !ok {
		t.Fatalf("embedSample has no properties: %v", reg.schemas["embedSample"])
	}
	for k := range written {
		if !hasKey(props, k) {
			t.Errorf("schema lacks %q, which encoding/json writes", k)
		}
	}
	if len(props) != len(written) {
		t.Errorf("schema keys %v; want the keys encoding/json writes %v", props, written)
	}
	if got := props["q"].(map[string]any)["description"]; got != "The query." {
		t.Errorf("q description %v; want the doc tag", got)
	}
	if got := props["product"].(map[string]any)["description"]; got != "Latest or Top." {
		t.Errorf("product description %v; want the doc tag", got)
	}
	if want := map[string]any{"$ref": "#/components/schemas/nullChild"}; !reflect.DeepEqual(props["child"], want) {
		t.Errorf("child: node %v, want only %v", props["child"], want)
	}
}

func zeroJSON(t *testing.T) map[string]any {
	t.Helper()
	b, err := json.Marshal(nullSample{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	return out
}

func sampleProps(t *testing.T) map[string]map[string]any {
	t.Helper()
	reg := newRegistry()
	reg.schemaFor(reflect.TypeFor[nullSample]())
	props, ok := reg.schemas["nullSample"]["properties"].(map[string]any)
	if !ok {
		t.Fatalf("nullSample has no properties: %v", reg.schemas["nullSample"])
	}
	out := map[string]map[string]any{}
	for k, v := range props {
		node, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("%s: node is %T", k, v)
		}
		out[k] = node
	}
	return out
}

func hasKey(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}
