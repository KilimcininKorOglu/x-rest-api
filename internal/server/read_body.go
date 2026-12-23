package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Limits of a JSON body.
const (
	maxBodyBytes      = 64 << 10 // every body without a larger limit of its own
	maxTextBodyBytes  = 1 << 20  // a 25,000-character tweet in \u escapes, a long chat
	maxImageBodyBytes = 8 << 20  // a base64 image of about 6 MB
)

// readQuery decodes the JSON body of a filtered read into v and answers 400
// when it cannot. An empty body leaves v at its zero value, so a read whose
// fields are all optional needs none, and the handler's own check names a
// missing required field. The body is read once, before an account is picked,
// so a rotating read does not read it again per account.
func readQuery(w http.ResponseWriter, r *http.Request, v any) bool {
	err := decodeBody(http.MaxBytesReader(w, r.Body, maxBodyBytes), v)
	return errors.Is(err, io.EOF) || !refuse(w, err)
}

// readWrite decodes the JSON body of a write into v and answers 400 when it
// cannot, an empty body included.
func readWrite(w http.ResponseWriter, r *http.Request, v any) bool {
	return readWriteUpTo(w, r, v, maxBodyBytes)
}

// readWriteUpTo is readWrite for a write whose body may take limit bytes.
func readWriteUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	return !refuse(w, decodeBody(http.MaxBytesReader(w, r.Body, limit), v))
}

// decodeBody decodes one JSON value into v. An unknown field is refused, so a
// misspelled filter or tweet field is a 400 instead of a request that silently
// ignores it; so is anything after the value. The error of an empty body wraps
// io.EOF.
func decodeBody(body io.Reader, v any) error {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return bodyError(err)
	}
	var extra json.RawMessage
	switch err := dec.Decode(&extra); {
	case errors.Is(err, io.EOF):
		return nil
	case err != nil:
		return bodyError(err)
	}
	return errors.New("invalid JSON body: more than one JSON value")
}

// bodyError words a decode error for the caller.
func bodyError(err error) error {
	if tooLarge, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return fmt.Errorf("the body is larger than %d KiB", tooLarge.Limit>>10)
	}
	return fmt.Errorf("invalid JSON body: %w", err)
}

// trimmed returns vals trimmed of spaces, without the blank ones, so [" "]
// adds no empty operator to a search.
func trimmed(vals []string) []string {
	var out []string
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// namedInt is one integer body field and its name, for range checks.
type namedInt struct {
	name  string
	value int
}

// nonNegative refuses the first negative value.
func nonNegative(fields ...namedInt) error {
	for _, f := range fields {
		if f.value < 0 {
			return fmt.Errorf("%s must not be negative", f.name)
		}
	}
	return nil
}
