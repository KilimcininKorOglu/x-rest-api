package main

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

// healthcheck returns an error when the server that listens on addr (":port") is
// not ready. The container image holds no shell or curl, so its health check
// runs this program. It never opens the database itself: only the server's own
// answer shows that the server can use it.
func healthcheck(addr string) error {
	// Longer than the server waits for its database, so its answer arrives.
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://127.0.0.1" + addr + "/ready")
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("the server is not ready: %s", resp.Status)
	}
	return errors.Join(err, resp.Body.Close())
}
