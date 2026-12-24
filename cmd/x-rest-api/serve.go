package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"x-rest-api/internal/logging"
	"x-rest-api/internal/server"
)

// drainTimes bounds how long a stop waits for the requests still running.
type drainTimes struct {
	requests time.Duration // every request may finish
	rest     time.Duration // what is left once the reads were ended
}

// stopTimes are the limits the server runs with. The stop_grace_period in
// docker-compose.yml must be longer than both together.
var stopTimes = drainTimes{requests: 10 * time.Second, rest: 5 * time.Second}

// serve answers requests on l with srv and runs jobs beside it, until ctx ends
// or l fails. Then it lets the running requests finish, calls stop, which must
// end ctx, and waits for every job, so nothing uses the database when it
// returns. Only a request that outlives both limits of t is left behind, and
// that is an error.
func serve(ctx context.Context, stop func(), l net.Listener, srv *http.Server, t drainTimes, jobs ...func()) error {
	base, endReads := context.WithCancelCause(context.Background())
	defer endReads(nil)
	srv.BaseContext = func(net.Listener) context.Context { return base }
	var running sync.WaitGroup
	for _, job := range jobs {
		running.Go(job)
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()

	var err error
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	logging.Infof(ctx, "x-rest-api shutting down")
	err = errors.Join(err, drain(srv, endReads, t))
	stop()
	running.Wait()
	return err
}

// drain takes no new request and waits for the running ones. Reads that take too
// long are ended; a write is not, because x.com may already have carried it out.
func drain(srv *http.Server, endReads context.CancelCauseFunc, t drainTimes) error {
	err := shutdown(srv, t.requests)
	if errors.Is(err, context.DeadlineExceeded) {
		endReads(server.ErrStopping)
		err = shutdown(srv, t.rest)
	}
	if err != nil {
		return fmt.Errorf("requests were still running at the stop: %w", err)
	}
	return nil
}

func shutdown(srv *http.Server, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return srv.Shutdown(ctx)
}
