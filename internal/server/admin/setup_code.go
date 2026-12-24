package admin

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"sync"

	"x-rest-api/internal/logging"
)

// setupCode is the one-time code the first-run setup asks for. The setup page
// is open to everyone who reaches the server, so the code proves the caller can
// read the server's log. It lives in memory only; the empty value means no code
// is waiting to be used.
type setupCode struct {
	mu   sync.Mutex
	code string
}

// announce creates a code and writes it to the log, unless one is waiting.
func (c *setupCode) announce() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.code != "" {
		return
	}
	c.code = rand.Text() // at least 128 random bits
	logging.Infof(context.Background(), "no admin exists yet: open /admin/setup and enter the setup code %s", c.code)
}

// matches reports whether given is the waiting code. It does not use the code
// up, so a typo elsewhere in the form costs nothing.
func (c *setupCode) matches(given string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code != "" && subtle.ConstantTimeCompare([]byte(c.code), []byte(given)) == 1
}

// spend ends the code after a setup.
func (c *setupCode) spend() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.code = ""
}
