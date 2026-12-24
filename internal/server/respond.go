package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"x-rest-api/internal/xapi"
)

// writeJSON encodes v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("respond: encode: %v", err)
	}
}

// writeData wraps a successful payload as {"data": ...}.
func writeData(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, map[string]any{"data": listOrValue(data)})
}

// listOrValue turns a nil slice into an empty one of the same type, so an empty
// list is written as [] rather than null. Every other value passes unchanged; a
// missing single object stays null.
func listOrValue(data any) any {
	rv := reflect.ValueOf(data)
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
	}
	return data
}

// writeDataCursor wraps a payload as {"data": ...} plus a top-level "next_cursor"
// when one is present, so paginated reads can be stepped manually.
func writeDataCursor(w http.ResponseWriter, data any, cursor string) {
	body := map[string]any{"data": listOrValue(data)}
	if cursor != "" {
		body["next_cursor"] = cursor
	}
	writeJSON(w, http.StatusOK, body)
}

// writeResult writes a read payload in the media type the route's negotiation
// picked from Accept: JSON (the default), CSV, RSS or x.com's raw reply. The next
// cursor goes in the X-Next-Cursor header in every format, and in next_cursor in
// JSON. A payload the picked format cannot carry is a 406; the route table offers
// CSV and RSS only for list payloads, so this answers a handler that broke that.
func writeResult(w http.ResponseWriter, r *http.Request, data any, cursor string) {
	if cursor != "" {
		w.Header().Set("X-Next-Cursor", cursor)
	}
	ok := true
	switch formatOf(r).media {
	case mediaCSV:
		ok = writeCSV(w, data)
	case mediaRSS:
		title, link := rssMeta(r)
		ok = writeRSS(w, title, link, data)
	case mediaRaw:
		writeRaw(w, data)
	default:
		writeDataCursor(w, data, cursor)
	}
	if !ok {
		w.Header().Del("X-Next-Cursor")
		writeError(w, http.StatusNotAcceptable, "this reply has no "+formatOf(r).media+" form")
	}
}

// writePartial writes what a batch read got before it had to stop, like
// writeResult, and names the users it did not read: in the X-Unread-Users header
// in every format, comma-separated, and in unread_users in JSON.
func writePartial(w http.ResponseWriter, r *http.Request, data any, unread []string) {
	w.Header().Set("X-Unread-Users", strings.Join(unread, ","))
	if formatOf(r).media != mediaJSON {
		writeResult(w, r, data, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": listOrValue(data), "unread_users": unread})
}

// writeRaw wraps x.com's unparsed reply as {"data": ...} under the raw media type.
func writeRaw(w http.ResponseWriter, data any) {
	w.Header().Set("content-type", mediaRaw+"; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(map[string]any{"data": listOrValue(data)}); err != nil {
		log.Printf("respond: encode raw: %v", err)
	}
}

// writeCSV renders a slice of flat structs as CSV, using json tags as headers and
// JSON-encoding any nested field. It returns false (writing nothing) when data is
// not a slice of structs, so the caller can report the error.
func writeCSV(w http.ResponseWriter, data any) bool {
	rv := reflect.ValueOf(data)
	if rv.Kind() != reflect.Slice {
		return false
	}
	elem := rv.Type().Elem()
	if elem.Kind() != reflect.Struct {
		return false
	}
	cols, tags := csvColumns(elem)
	w.Header().Set("content-type", "text/csv; charset=utf-8")
	// The status and headers are sent with the first row, so a failed write can
	// only be logged.
	if err := writeCSVRows(csv.NewWriter(w), cols, rv, tags); err != nil {
		log.Printf("server: write csv: %v", err)
	}
	return true
}

// writeCSVRows writes the header row and one row per element of rv, then
// flushes, and returns the first write error.
func writeCSVRows(cw *csv.Writer, cols []string, rv reflect.Value, tags []csvField) error {
	if err := cw.Write(cols); err != nil {
		return err
	}
	for i := 0; i < rv.Len(); i++ {
		row := make([]string, len(tags))
		item := rv.Index(i)
		for j := range tags {
			row[j] = csvCell(item.Field(tags[j].index))
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// csvField pairs a struct field's header name with its index.
type csvField struct {
	name  string
	index int
}

// csvColumns derives CSV headers from a struct's json tags, skipping tag "-".
func csvColumns(t reflect.Type) ([]string, []csvField) {
	var cols []string
	var fields []csvField
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		cols = append(cols, name)
		fields = append(fields, csvField{name: name, index: i})
	}
	return cols, fields
}

// formulaStarts are the characters that make a spreadsheet read a cell as a
// formula, as OWASP lists them under CSV Injection.
const formulaStarts = "=+-@\t\r\n＝＋－＠"

// csvText returns s so that a spreadsheet opens it as text: a cell that would
// start a formula, after any leading spaces, gets a leading apostrophe.
func csvText(s string) string {
	if strings.IndexAny(strings.TrimLeft(s, " "), formulaStarts) == 0 {
		return "'" + s
	}
	return s
}

// csvCell renders one field value: text through csvText, other scalars
// directly, anything nested as JSON.
func csvCell(v reflect.Value) string {
	switch v.Kind() {
	case reflect.String:
		return csvText(v.String())
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'f', -1, 64)
	}
	if v.IsZero() {
		return ""
	}
	b, err := json.Marshal(v.Interface())
	if err != nil {
		return ""
	}
	return string(b)
}

// writeError wraps an error message as {"error": {"message": ...}}.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": msg}})
}

// statusCallerGone is the status of a read whose caller closed the connection.
// Nobody receives it: it keeps such a read out of the server errors in the
// request log and the metrics. No standard code exists for this; 499 is the
// one common proxies log.
const statusCallerGone = 499

// ErrStopping ends the context of the reads that still run when the server
// stops. Unlike a caller that closed the connection, their callers still wait.
var ErrStopping = errors.New("the server is stopping; repeat the request")

// fail maps a client/upstream error to an HTTP status, writes it, and records the
// upstream status and message on the request for logging. Upstream non-2xx statuses
// are mirrored (so callers see rate limits); a missing transaction id is a 400;
// a caller that closed the connection is statusCallerGone; a read the stopping
// server ended is a 503; anything else is a 502.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	up, isUp := errors.AsType[*xapi.UpstreamError](err)
	_, isTx := errors.AsType[*xapi.TxRequiredError](err)
	if ri := getReqInfo(r); ri != nil {
		ri.errMsg = err.Error()
		if isUp {
			ri.upstreamStatus = &up.Status
		}
	}
	switch {
	case isTx, errors.Is(err, xapi.ErrBadInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, xapi.ErrUserNotFound), errors.Is(err, xapi.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, xapi.ErrNoteRefused), errors.Is(err, xapi.ErrDMRefused):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, xapi.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case isUp:
		setRetryAfter(w, up.RetryAfter)
		writeError(w, upstreamStatus(up), err.Error())
	case errors.Is(err, context.Canceled):
		writeError(w, statusCallerGone, "the caller closed the connection")
	case errors.Is(err, ErrStopping):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

// setRetryAfter sets Retry-After to wait in whole seconds, rounded up, when the
// wait is known.
func setRetryAfter(w http.ResponseWriter, wait time.Duration) {
	if wait <= 0 {
		return
	}
	w.Header().Set("Retry-After", strconv.FormatInt(int64(math.Ceil(wait.Seconds())), 10))
}

// upstreamStatus is the HTTP status for an upstream error: x.com's own status when
// it is an error status, else 502. x.com reports some failures inside a 2xx reply,
// and mirroring that status would hand the caller a success with an error body.
// A refused search is 429, the same answer the caller gets for a rate limit.
func upstreamStatus(up *xapi.UpstreamError) int {
	if up.Refused {
		return http.StatusTooManyRequests
	}
	if up.Status >= 400 {
		return up.Status
	}
	return http.StatusBadGateway
}
