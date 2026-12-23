package xapi

import (
	"encoding/json"
	"io"
	"path"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// scriptReply is one reply of a scriptX.
type scriptReply struct {
	status int
	body   string
}

// scriptX answers each request by the last segment of its path (the op name of
// a GraphQL call). The replies of a name are given in order and the last one
// repeats; a name with none is a 404. It records every request and body.
type scriptX struct {
	tls_client.HttpClient
	replies map[string][]scriptReply
	names   []string
	reqs    []*http.Request
	bodies  []string
}

func (x *scriptX) Do(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		b, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		body = b
	}
	name := path.Base(req.URL.Path)
	x.names = append(x.names, name)
	x.reqs = append(x.reqs, req)
	x.bodies = append(x.bodies, string(body))
	r := scriptReply{status: http.StatusNotFound, body: `{}`}
	if left := x.replies[name]; len(left) > 0 {
		r = left[0]
		if len(left) > 1 {
			x.replies[name] = left[1:]
		}
	}
	return &http.Response{StatusCode: r.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(r.body))}, nil
}

// session returns a session whose x.com is x.
func (x *scriptX) session() *Session { return NewSessionWithClient(x, "pinned") }

// client returns alice's client on a session whose x.com is x.
func (x *scriptX) client() *XClient {
	return NewClientFor(x.session(), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
}

// asked returns the names of the requests so far, in order.
func (x *scriptX) asked() string { return strings.Join(x.names, " ") }

// answers is a list of replies with status 200, one per body.
func answers(bodies ...string) []scriptReply {
	out := make([]scriptReply, 0, len(bodies))
	for _, b := range bodies {
		out = append(out, scriptReply{status: http.StatusOK, body: b})
	}
	return out
}

// decodeInto decodes a JSON text a test sent or got.
func decodeInto(t *testing.T, text string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
}
