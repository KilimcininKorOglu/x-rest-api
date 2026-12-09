package xapi

import (
	"io"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// credsFake answers every request with body and records the method, path and
// transaction id of the last one.
type credsFake struct {
	tls_client.HttpClient
	body               string
	method, path, txID string
}

func (f *credsFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	f.method, f.path = req.Method, req.URL.Path
	if v := req.Header["x-client-transaction-id"]; len(v) == 1 {
		f.txID = v[0]
	}
	return &fhttp.Response{StatusCode: 200, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func credsClient(f *credsFake) *XClient {
	return NewClientFor(NewSessionWithClient(f, "pinned"), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
}

// TestSuspendedReadsVerifyCredentials checks Suspended makes the web client's
// call, a GET of account/verify_credentials.json with a transaction id (x.com
// answers 404 code 34 without one, measured live), and returns its flag.
func TestSuspendedReadsVerifyCredentials(t *testing.T) {
	for _, want := range []bool{true, false} {
		body := `{"id_str":"1","screen_name":"alice","suspended":false}`
		if want {
			body = `{"id_str":"1","screen_name":"alice","suspended":true}`
		}
		f := &credsFake{body: body}
		got, err := credsClient(f).Suspended()
		if err != nil {
			t.Fatalf("Suspended: %v", err)
		}
		if got != want {
			t.Errorf("Suspended = %v for %s, want %v", got, body, want)
		}
		if f.method != fhttp.MethodGet || f.path != "/i/api/1.1/account/verify_credentials.json" || f.txID != "pinned" {
			t.Errorf("request %s %s tx %q; want GET /i/api/1.1/account/verify_credentials.json with the transaction id", f.method, f.path, f.txID)
		}
	}
}

// TestSuspendedRefusesReplyWithoutFlag checks a reply that lacks the suspended
// flag is an error, so a changed reply never reads as "not suspended".
func TestSuspendedRefusesReplyWithoutFlag(t *testing.T) {
	for _, body := range []string{`{"id_str":"1","screen_name":"alice"}`, `{"suspended":"no"}`} {
		got, err := credsClient(&credsFake{body: body}).Suspended()
		if err == nil {
			t.Errorf("Suspended = %v, nil for %s; want an error", got, body)
		}
	}
}
