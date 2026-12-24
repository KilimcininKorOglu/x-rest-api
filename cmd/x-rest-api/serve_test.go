package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"x-rest-api/internal/server"
)

// stopRig is a server that runs under serve, with one request under way.
type stopRig struct {
	stop  func()
	done  <-chan error  // gets the result of serve
	reply <-chan string // gets the status and body of the request
}

// serveOne runs h under serve with the limits d and the background job job, and
// returns once h works on a request.
func serveOne(t *testing.T, d drainTimes, h http.HandlerFunc, job func(context.Context)) stopRig {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	entered := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		h(w, r)
	})}
	done, reply := make(chan error, 1), make(chan string, 1)
	go func() { done <- serve(ctx, stop, l, srv, d, func() { job(ctx) }) }()
	go func() { reply <- fetch("http://" + l.Addr().String()) }()
	receive(t, entered, "the request did not reach the handler")
	return stopRig{stop: stop, done: done, reply: reply}
}

// fetch returns the status and body of a GET, or its error.
func fetch(url string) string {
	resp, err := http.Get(url)
	if err != nil {
		return err.Error()
	}
	body, err := io.ReadAll(resp.Body)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return err.Error()
	}
	return fmt.Sprintf("%d %s", resp.StatusCode, body)
}

// receive returns the next value of c, and fails the test with msg when none
// comes.
func receive[T any](t *testing.T, c <-chan T, msg string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal(msg)
		panic("unreachable")
	}
}

// wantRunning checks the server has not ended yet.
func (g stopRig) wantRunning(t *testing.T, while string) {
	t.Helper()
	select {
	case err := <-g.done:
		t.Fatalf("the server ended while %s was running: %v", while, err)
	case <-time.After(50 * time.Millisecond):
	}
}

func untilStopped(ctx context.Context) { <-ctx.Done() }

// TestStopWaitsForRequestsAndJobs checks a stop lets a running request answer
// and a background job end before the server returns, because the database
// closes right after that.
func TestStopWaitsForRequestsAndJobs(t *testing.T) {
	answer, finish := make(chan struct{}), make(chan struct{})
	g := serveOne(t, drainTimes{requests: 10 * time.Second, rest: time.Second},
		func(w http.ResponseWriter, _ *http.Request) {
			<-answer
			if _, err := io.WriteString(w, "saved"); err != nil {
				t.Errorf("write: %v", err)
			}
		},
		func(ctx context.Context) {
			<-ctx.Done()
			<-finish
		})
	g.stop()
	g.wantRunning(t, "a request")
	close(answer)
	if got := receive(t, g.reply, "no reply"); got != "200 saved" {
		t.Errorf("reply %q, want 200 saved", got)
	}
	g.wantRunning(t, "a job")
	close(finish)
	if err := receive(t, g.done, "the server did not end"); err != nil {
		t.Errorf("the stop returned %v", err)
	}
}

// TestStopEndsReadsThatTakeTooLong checks a request that outlasts the first
// limit is told that the server is stopping, so it can still answer its caller,
// and that such a stop is not an error.
func TestStopEndsReadsThatTakeTooLong(t *testing.T) {
	cause := make(chan error, 1)
	g := serveOne(t, drainTimes{requests: 20 * time.Millisecond, rest: 10 * time.Second},
		func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			cause <- context.Cause(r.Context())
			w.WriteHeader(http.StatusServiceUnavailable)
		}, untilStopped)
	g.stop()
	if err := receive(t, cause, "the request was not ended"); !errors.Is(err, server.ErrStopping) {
		t.Errorf("the request ended with %v, want ErrStopping", err)
	}
	if got := receive(t, g.reply, "no reply"); got != "503 " {
		t.Errorf("reply %q, want 503", got)
	}
	if err := receive(t, g.done, "the server did not end"); err != nil {
		t.Errorf("the stop returned %v", err)
	}
}

// TestStopReportsARequestLeftBehind checks a request that outlasts both limits,
// such as a write x.com does not answer, does not keep the server from ending,
// and that the server says so.
func TestStopReportsARequestLeftBehind(t *testing.T) {
	answer := make(chan struct{})
	g := serveOne(t, drainTimes{requests: 20 * time.Millisecond, rest: 20 * time.Millisecond},
		func(http.ResponseWriter, *http.Request) { <-answer }, untilStopped)
	g.stop()
	if err := receive(t, g.done, "the server did not end"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the stop returned %v, want the time limit", err)
	}
	close(answer)
	receive(t, g.reply, "no reply")
}

// TestBrokenListenerStopsTheJobs checks a server whose port fails ends its jobs
// and returns the failure instead of running on without a port.
func TestBrokenListenerStopsTheJobs(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("close the port: %v", err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, stop, l, &http.Server{}, stopTimes, func() { untilStopped(ctx) })
	}()
	if err := receive(t, done, "the server did not end"); !errors.Is(err, net.ErrClosed) {
		t.Errorf("serve returned %v, want the failure of the port", err)
	}
}
