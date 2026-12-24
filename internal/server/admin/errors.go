package admin

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"x-rest-api/internal/logging"
	"x-rest-api/internal/store"
)

// internalText is what the panel shows for an error that was not written for
// the operator: a database, template or hash failure names tables and files.
const internalText = "the server could not finish this; its log has the reason"

// shownError is an error with a text written for the operator. Every other
// error reaches the browser as internalText, and the log keeps its full text.
type shownError struct {
	text  string
	cause error // logged only; nil when the text says it all
}

func (e *shownError) Error() string {
	if e.cause == nil {
		return e.text
	}
	return e.text + ": " + e.cause.Error()
}

func (e *shownError) Unwrap() error { return e.cause }

// refusal returns an error whose whole text is shown.
func refusal(format string, args ...any) error {
	return &shownError{text: fmt.Sprintf(format, args...)}
}

// explain shows text for err and keeps err for the log.
func explain(err error, text string) error {
	return &shownError{text: text, cause: err}
}

// operatorText returns what the panel shows for err.
func operatorText(err error) string {
	var shown *shownError
	if errors.As(err, &shown) {
		return shown.text
	}
	return internalText
}

// noRow names the row an action did not find; any other error passes.
func noRow(err error, what string, id int64) error {
	if errors.Is(err, sql.ErrNoRows) {
		return refusal("no %s with id %d", what, id)
	}
	return err
}

// labelTaken names the account that already has a label; any other error passes.
func labelTaken(err error, label string) error {
	if errors.Is(err, store.ErrLabelTaken) {
		return refusal("account @%s already exists", label)
	}
	return err
}

// adminChanged asks for a new sign-in when the password changed meanwhile; any
// other error passes.
func adminChanged(err error) error {
	if errors.Is(err, store.ErrAdminChanged) {
		return refusal("%v, sign in again", store.ErrAdminChanged)
	}
	return err
}

// upstreamFailure shows what x.com or the connection to it reported, after
// prefix. A failure of the database on the way is not shown.
func upstreamFailure(prefix string, err error) error {
	if errors.Is(err, store.ErrStorage) {
		return explain(err, prefix+": "+internalText)
	}
	return refusal("%s: %v", prefix, err)
}

// fail answers a page whose data could not be read. A page built from a failed
// read would show empty tables that look like "no accounts" or "no keys", so an
// error is shown instead.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	logFailure(r, err)
	http.Error(w, operatorText(err), http.StatusInternalServerError)
}

// logFailure logs an error the panel shows: the browser drops it after one page
// view. The path names the action and its target id; EscapedPath keeps a line
// break in the path out of the log.
func logFailure(r *http.Request, err error) {
	logging.Errorf(r.Context(), "admin: %s %s: %v", r.Method, r.URL.EscapedPath(), err)
}

// flashFail logs err and shows its operator text on the next page.
func flashFail(w http.ResponseWriter, r *http.Request, err error) {
	logFailure(r, err)
	setFlash(w, r, "err", operatorText(err))
}

// flashErr shows err, or okMsg when there is none.
func flashErr(w http.ResponseWriter, r *http.Request, err error, okMsg string) {
	if err != nil {
		flashFail(w, r, err)
		return
	}
	setFlash(w, r, "ok", okMsg)
}
