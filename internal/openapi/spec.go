package openapi

// Build assembles an OpenAPI 3.0.3 document from a route table. The response and
// request-body schemas are derived from the real Go types by reflection (see
// schema.go), so the document stays in sync with the code. Successful responses
// are wrapped as {"data": <schema>}; failures share one Error component, matching
// the server's writeData/writeError envelopes.

import (
	"reflect"
	"strconv"
	"strings"
)

// Param describes one query or header parameter (path params are derived from
// the route path automatically).
type Param struct {
	Name     string
	In       string // "header"; /v1 takes no query parameters, and path parameters come from Path
	Desc     string
	Required bool
	Type     string // "string" (default), "integer", or "boolean"
}

// FormField is one field of a multipart form: a text, or the bytes of a file.
type FormField struct {
	Name     string
	Desc     string
	Required bool
	File     bool
}

// Route is one operation's metadata. Response and RequestBody hold a sample value
// of the real type; only its reflect.Type is used, never the value.
type Route struct {
	Method      string
	Path        string // full path, e.g. /v1/users/{handle}/tweets
	Summary     string
	Tag         string
	Params      []Param
	RequestBody any // nil when the operation has no body
	// OptionalBody marks a RequestBody whose fields are all optional, so the
	// operation also takes no body.
	OptionalBody bool
	// Form lists the fields of a multipart/form-data body, which the operation
	// takes instead of a RequestBody.
	Form        []FormField
	Response    any // success payload placed under "data"; nil for an empty object
	Status      int // success status, default 200
	Secured     bool
	Accountless bool // the route reads with no x.com account, so X-Account is not documented
	// Produces lists the media types the success response comes in, the first
	// being the default; empty means application/json only.
	Produces []string
	// NextCursor documents the X-Next-Cursor response header and the next_cursor
	// field of a paged read.
	NextCursor bool
	// UnreadUsers documents the X-Unread-Users response header and the
	// unread_users field of a batch read that can answer a part of its users.
	UnreadUsers bool
}

// Media types Produces may name beside application/json. CSV and RSS bodies
// are text; the raw type is x.com's reply wrapped as {"data": ...}.
const (
	MediaCSV = "text/csv"
	MediaRSS = "application/rss+xml"
	MediaRaw = "application/vnd.x-rest-api.raw+json"
)

// Build returns the full OpenAPI document as a JSON-serializable map.
// errorCodes are the values the code of a failure can have.
func Build(title, description, version, serverURL string, errorCodes []string, routes []Route) map[string]any {
	reg := newRegistry()
	paths := map[string]any{}
	for _, rt := range routes {
		item, _ := paths[rt.Path].(map[string]any)
		if item == nil {
			item = map[string]any{}
		}
		item[strings.ToLower(rt.Method)] = operation(reg, rt)
		paths[rt.Path] = item
	}

	comps := reg.components()
	comps["Error"] = errorSchema(errorCodes)
	return map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": title, "description": description, "version": version},
		"servers": []any{map[string]any{"url": serverURL}},
		"paths":   paths,
		"components": map[string]any{
			"schemas": comps,
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{"type": "http", "scheme": "bearer"},
			},
		},
	}
}

// operation renders a single method on a path.
func operation(reg *registry, rt Route) map[string]any {
	op := map[string]any{
		"summary":    rt.Summary,
		"parameters": parameters(rt),
		"responses":  responses(reg, rt),
	}
	if rt.Tag != "" {
		op["tags"] = []any{rt.Tag}
	}
	if rt.RequestBody != nil {
		op["requestBody"] = map[string]any{
			"required": !rt.OptionalBody,
			"content":  jsonContent(reg.schemaFor(reflect.TypeOf(rt.RequestBody))),
		}
	}
	if len(rt.Form) > 0 {
		op["requestBody"] = map[string]any{
			"required": true,
			"content":  map[string]any{"multipart/form-data": map[string]any{"schema": formSchema(rt.Form)}},
		}
	}
	if rt.Secured {
		op["security"] = []any{map[string]any{"bearerAuth": []any{}}}
	}
	return op
}

// formSchema is the object schema of a multipart form.
func formSchema(fields []FormField) map[string]any {
	props, required := map[string]any{}, []string{}
	for _, f := range fields {
		schema := map[string]any{"type": "string", "description": f.Desc}
		if f.File {
			schema["format"] = "binary"
		}
		if f.Required {
			required = append(required, f.Name)
		}
		props[f.Name] = schema
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

// parameters merges auto-derived path params, the optional X-Account header
// (left out on an accountless route, which has no account to pin), and the
// route's explicit query/header params.
func parameters(rt Route) []map[string]any {
	out := pathParams(rt.Path)
	if !rt.Accountless {
		out = append(out, map[string]any{
			"name": "X-Account", "in": "header", "required": false,
			"description": "Pin the request to a specific account label instead of rotating. A key bound to an account may name only that account.",
			"schema":      map[string]any{"type": "string"},
		})
	}
	for _, p := range rt.Params {
		out = append(out, paramNode(p))
	}
	return out
}

// pathParams extracts {name} tokens from a path as required string params.
func pathParams(path string) []map[string]any {
	var out []map[string]any
	for seg := range strings.SplitSeq(path, "/") {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			out = append(out, map[string]any{
				"name": seg[1 : len(seg)-1], "in": "path", "required": true,
				"schema": map[string]any{"type": "string"},
			})
		}
	}
	return out
}

func paramNode(p Param) map[string]any {
	typ := p.Type
	if typ == "" {
		typ = "string"
	}
	return map[string]any{
		"name": p.Name, "in": p.In, "required": p.Required,
		"description": p.Desc,
		"schema":      map[string]any{"type": typ},
	}
}

// responses builds the success (data-wrapped) and default (error) responses.
func responses(reg *registry, rt Route) map[string]any {
	status := rt.Status
	if status == 0 {
		status = 200
	}
	dataSchema := map[string]any{"type": "object"}
	if rt.Response != nil {
		dataSchema = reg.schemaFor(reflect.TypeOf(rt.Response))
	}
	success := map[string]any{
		"description": "Success",
		"content":     successContent(rt, dataSchema),
	}
	if h := successHeaders(rt); len(h) > 0 {
		success["headers"] = h
	}
	return map[string]any{
		strconv.Itoa(status): success,
		"default": map[string]any{
			"description": "Error",
			"content":     jsonContent(map[string]any{"$ref": "#/components/schemas/Error"}),
			"headers": map[string]any{"Retry-After": map[string]any{
				"description": "Seconds to wait before the next try, on a 429 or 503; absent when the wait is unknown or another account is free now.",
				"schema":      map[string]any{"type": "integer"},
			}},
		},
	}
}

// successHeaders documents the response headers a successful reply can carry.
func successHeaders(rt Route) map[string]any {
	h := map[string]any{}
	if rt.NextCursor {
		h["X-Next-Cursor"] = map[string]any{
			"description": "Cursor of the next page; absent once the list ends. Send it back as X-Cursor.",
			"schema":      map[string]any{"type": "string"},
		}
	}
	if rt.UnreadUsers {
		h["X-Unread-Users"] = map[string]any{
			"description": "Users the reply does not cover, comma-separated, because the accounts ran out of requests or x.com failed; absent when every user was read. Send them again as handles or ids.",
			"schema":      map[string]any{"type": "string"},
		}
	}
	return h
}

// jsonProperties are the top-level fields of a JSON success reply.
func jsonProperties(rt Route, dataSchema map[string]any) map[string]any {
	props := map[string]any{"data": dataSchema}
	if rt.NextCursor {
		props["next_cursor"] = map[string]any{
			"type":        "string",
			"description": "The cursor of X-Next-Cursor; absent once the list ends.",
		}
	}
	if rt.UnreadUsers {
		props["unread_users"] = map[string]any{
			"type": "array", "items": map[string]any{"type": "string"},
			"description": "The users of X-Unread-Users; absent when every user was read.",
		}
	}
	return props
}

// successContent lists one content entry per media type the route produces:
// JSON wraps the payload as {"data": ...}, the raw type wraps x.com's reply the
// same way, and CSV and RSS are text.
func successContent(rt Route, dataSchema map[string]any) map[string]any {
	produces := rt.Produces
	if len(produces) == 0 {
		produces = []string{"application/json"}
	}
	out := map[string]any{}
	for _, m := range produces {
		var schema map[string]any
		switch m {
		case MediaCSV, MediaRSS:
			schema = map[string]any{"type": "string"}
		case MediaRaw:
			schema = map[string]any{"type": "object", "properties": map[string]any{
				"data": map[string]any{"type": "object", "description": "x.com's reply as is"},
			}}
		default:
			schema = map[string]any{"type": "object", "properties": jsonProperties(rt, dataSchema)}
		}
		out[m] = map[string]any{"schema": schema}
	}
	return out
}

func jsonContent(schema map[string]any) map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": schema}}
}

// errorSchema is the shared {"error": {"code": string, "message": string}}
// envelope.
func errorSchema(codes []string) map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{"error"},
		"properties": map[string]any{
			"error": map[string]any{
				"type":     "object",
				"required": []string{"code", "message"},
				"properties": map[string]any{
					"code":    map[string]any{"type": "string", "enum": codes},
					"message": map[string]any{"type": "string"},
				},
			},
		},
	}
}
