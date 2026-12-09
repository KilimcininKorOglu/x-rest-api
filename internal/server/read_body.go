package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxReadBodyBytes bounds the JSON body of a filtered read.
const maxReadBodyBytes = 64 << 10

// readQuery decodes the JSON body of a filtered read into v and answers 400
// when it cannot. An empty body leaves v at its zero value, so a read whose
// fields are all optional needs none, and the handler's own check names a
// missing required field. The body is read once, before an account is picked,
// so a rotating read does not read it again per account.
func readQuery(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := decodeQuery(http.MaxBytesReader(w, r.Body, maxReadBodyBytes), v); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// decodeQuery decodes one JSON value into v. An unknown field is refused, so
// a misspelled filter or a cursor sent in the body is a 400 instead of a read
// that silently ignores it; so is anything after the value.
func decodeQuery(body io.Reader, v any) error {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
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
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return fmt.Errorf("the body is larger than %d KiB", maxReadBodyBytes>>10)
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
