package xapi

import (
	"fmt"

	http "github.com/bogdanfinn/fhttp"
)

// verifyCredentialsPath is the REST 1.1 account read that names the signed-in
// account's suspension state. x.com answers it 404 code 34 when the request
// carries no x-client-transaction-id, so the id is derived from this path.
const verifyCredentialsPath = "/i/api/1.1/account/verify_credentials.json"

// Suspended reports whether x.com marks the account suspended, read from the
// suspended flag of account/verify_credentials.json. A reply without that flag
// is an error, so a changed reply never reads as "not suspended".
func (c *XClient) Suspended() (bool, error) {
	const op = "VerifyCredentials"
	send := func() (map[string]any, int, error) { return c.getWithTx(op, verifyCredentialsPath) }
	out, err := sendWithKeyRetry(send, c.sess.rebuildTransactionKey, true)
	if err != nil {
		return false, err
	}
	suspended, ok := out["suspended"].(bool)
	if !ok {
		return false, fmt.Errorf("%s: reply has no suspended flag", op)
	}
	return suspended, nil
}

// getWithTx sends one REST 1.1 GET to x.com with an x-client-transaction-id
// derived from path, and returns the decoded reply and the gen of the key that
// made the id (0 for a pinned id).
func (c *XClient) getWithTx(op, path string) (map[string]any, int, error) {
	tx, gen, err := c.sess.transactionID(http.MethodGet, path)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://x.com"+path, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	req.Header = c.sess.headers(c.acct, "en", tx)
	out, err := c.doForm(op, req)
	return out, gen, err
}
