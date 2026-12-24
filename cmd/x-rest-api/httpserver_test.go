package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"x-rest-api/internal/httpcache"
)

// stallLimit is the limit the tests give the server; giveUp is how long a test
// waits for the server to act on it.
const (
	stallLimit = 200 * time.Millisecond
	giveUp     = 5 * time.Second
)

// dialServer serves handler on a loopback listener with every limit set to
// stallLimit and returns a client connection to it.
func dialServer(t *testing.T, handler http.HandlerFunc) net.Conn {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := newHTTPServer("", handler, connTimeouts{header: stallLimit, read: stallLimit, write: stallLimit, idle: stallLimit})
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Errorf("close server: %v", err)
		}
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	})
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close connection: %v", err)
		}
	})
	if err := conn.SetReadDeadline(time.Now().Add(giveUp)); err != nil {
		t.Fatalf("set client deadline: %v", err)
	}
	return conn
}

// send writes a raw request to the server.
func send(t *testing.T, conn net.Conn, raw string) {
	t.Helper()
	if _, err := io.WriteString(conn, raw); err != nil {
		t.Fatalf("send request: %v", err)
	}
}

// TestServerDropsWithheldBody checks a client that sends its headers and then
// withholds the body does not hold the handler: the body read fails.
func TestServerDropsWithheldBody(t *testing.T) {
	readErr := make(chan error, 1)
	conn := dialServer(t, func(_ http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		readErr <- err
	})
	send(t, conn, "POST /admin/login HTTP/1.1\r\nHost: test\r\nContent-Length: 10\r\n\r\ncsrf")
	select {
	case err := <-readErr:
		if err == nil {
			t.Error("the read of a withheld body returned no error")
		}
	case <-time.After(giveUp):
		t.Error("the handler still waits for a withheld body")
	}
}

// TestServerDropsStalledReader checks a client that never reads its reply does
// not hold the handler: the write fails, for a plain and for a gzip reply.
func TestServerDropsStalledReader(t *testing.T) {
	// Random bytes, so gzip cannot shrink them into the socket buffers.
	chunk := make([]byte, 1<<20)
	if _, err := rand.Read(chunk); err != nil {
		t.Fatalf("random chunk: %v", err)
	}
	for _, accept := range []string{"identity", "gzip"} {
		writeErr := make(chan error, 1)
		conn := dialServer(t, httpcache.Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			var err error
			for range 256 {
				if _, err = w.Write(chunk); err != nil {
					break
				}
			}
			writeErr <- err
		})).ServeHTTP)
		send(t, conn, "GET / HTTP/1.1\r\nHost: test\r\nAccept-Encoding: "+accept+"\r\n\r\n")
		select {
		case err := <-writeErr:
			if err == nil {
				t.Errorf("%s: 256 MiB went to a client that reads nothing", accept)
			}
		case <-time.After(giveUp):
			t.Errorf("%s: the handler still waits for a client that reads nothing", accept)
		}
	}
}

// TestServerClosesIdleConnection checks a keep-alive connection without a next
// request is closed.
func TestServerClosesIdleConnection(t *testing.T) {
	conn := dialServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	send(t, conn, "GET / HTTP/1.1\r\nHost: test\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d, want 204", resp.StatusCode)
	}
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		t.Errorf("read on an idle connection: %v, want EOF", err)
	}
}

// TestServerLetsSlowHandlerAnswer checks the limits bound the client, not the
// handler: a write to x.com that outlasts them still reaches the client, which
// would otherwise see a dropped connection and send the write again.
func TestServerLetsSlowHandlerAnswer(t *testing.T) {
	conn := dialServer(t, func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Errorf("read body: %v", err)
		}
		select {
		case <-r.Context().Done():
			t.Error("the request was cancelled while the handler worked")
		case <-time.After(3 * stallLimit):
		}
		w.WriteHeader(http.StatusCreated)
	})
	send(t, conn, "POST / HTTP/1.1\r\nHost: test\r\nContent-Length: 2\r\n\r\n{}")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("status %d, want 201", resp.StatusCode)
	}
}
