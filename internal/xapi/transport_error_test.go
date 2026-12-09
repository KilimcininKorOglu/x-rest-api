package xapi

import (
	"errors"
	"io"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// refusingClient is an account transport whose proxy refuses every connection.
type refusingClient struct{ tls_client.HttpClient }

func (refusingClient) Do(*fhttp.Request) (*fhttp.Response, error) {
	return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
}

// suspendedClient is an x.com that answers every request with 403 code 64.
type suspendedClient struct{ tls_client.HttpClient }

func (suspendedClient) Do(*fhttp.Request) (*fhttp.Response, error) {
	body := `{"errors":[{"code":64,"message":"Your account is suspended"}]}`
	return &fhttp.Response{StatusCode: 403, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// TestUnreachedRequestIsTransportError checks a request that gets no reply
// from x.com, through a dead proxy or a transport that cannot be built, fails
// with a TransportError, the class the pool rotates past.
func TestUnreachedRequestIsTransportError(t *testing.T) {
	builds := map[string]func(string, bool) (tls_client.HttpClient, error){
		"dead proxy": func(string, bool) (tls_client.HttpClient, error) { return refusingClient{}, nil },
		"build fails": func(string, bool) (tls_client.HttpClient, error) {
			return nil, errors.New("unsupported proxy scheme")
		},
	}
	for name, build := range builds {
		s := &Session{client: &countFake{}, txID: "pinned", build: build}
		_, err := NewClientFor(s, Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b"}).Me()
		if _, ok := errors.AsType[*TransportError](err); !ok {
			t.Errorf("%s: Me err = %v (%T), want a TransportError", name, err, err)
		}
	}
}

// TestRefusedReplyIsNoTransportError checks an x.com reply, even a refusal,
// is not a TransportError: only a request x.com never answered is one.
func TestRefusedReplyIsNoTransportError(t *testing.T) {
	s := NewSessionWithClient(suspendedClient{}, "pinned")
	_, err := NewClientFor(s, Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b"}).Me()
	if _, ok := errors.AsType[*TransportError](err); ok || err == nil {
		t.Errorf("Me err = %v, want an upstream error that is no TransportError", err)
	}
}
