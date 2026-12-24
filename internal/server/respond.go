package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"x-rest-api/internal/logging"
	"x-rest-api/internal/xapi"
)

// replyContext names the request a reply belongs to, for the log lines of the
// functions that only have the reply.
func replyContext(w http.ResponseWriter) context.Context {
	return logging.WithRequestID(context.Background(), w.Header().Get("X-Request-Id"))
}

// writeJSON encodes v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		logging.Warnf(replyContext(w), "respond: encode: %v", err)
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
		logging.Warnf(replyContext(w), "respond: encode raw: %v", err)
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
		logging.Warnf(replyContext(w), "server: write csv: %v", err)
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

// The codes of a failure, for a program that must tell the causes apart: several
// causes share a status, and the text of a message can change.
const (
	codeInvalidRequest   = "invalid_request"
	codeAccountRequired  = "account_required"
	codeUnknownAccount   = "unknown_account"
	codeUnauthorized     = "unauthorized"
	codeForbidden        = "forbidden"
	codeOtherAccount     = "other_account"
	codeAccountDisabled  = "account_disabled"
	codeWritesDisabled   = "writes_disabled"
	codeWriteNotAllowed  = "write_not_allowed"
	codeNotFound         = "not_found"
	codeMethodNotAllowed = "method_not_allowed"
	codeNotAcceptable    = "not_acceptable"
	codeConflict         = "conflict"
	codeRateLimited      = "rate_limited"
	codeDailyLimit       = "daily_limit"
	codeInternal         = "internal_error"
	codeUpstream         = "upstream_error"
	codeNoAccount        = "no_account"
	codeUnavailable      = "unavailable"
	codeStopping         = "stopping"
)

// errorCodes lists every code for the API document.
var errorCodes = []string{
	codeInvalidRequest, codeAccountRequired, codeUnknownAccount, codeUnauthorized,
	codeForbidden, codeOtherAccount, codeAccountDisabled, codeWritesDisabled,
	codeWriteNotAllowed, codeNotFound, codeMethodNotAllowed, codeNotAcceptable,
	codeConflict, codeRateLimited, codeDailyLimit, codeInternal, codeUpstream,
	codeNoAccount, codeUnavailable, codeStopping,
}

// statusCodes is the code of a failure whose status alone names its cause.
var statusCodes = map[int]string{
	http.StatusBadRequest:          codeInvalidRequest,
	http.StatusUnauthorized:        codeUnauthorized,
	http.StatusForbidden:           codeForbidden,
	http.StatusNotFound:            codeNotFound,
	http.StatusMethodNotAllowed:    codeMethodNotAllowed,
	http.StatusNotAcceptable:       codeNotAcceptable,
	http.StatusConflict:            codeConflict,
	http.StatusTooManyRequests:     codeRateLimited,
	http.StatusInternalServerError: codeInternal,
	http.StatusBadGateway:          codeUpstream,
	http.StatusServiceUnavailable:  codeUnavailable,
}

// errorBody is the body of every failure.
func errorBody(code, msg string) map[string]any {
	return map[string]any{"error": map[string]string{"code": code, "message": msg}}
}

// writeError answers a failure with the code of its status.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeErrorCode(w, status, statusCodes[status], msg)
}

// writeErrorCode answers a failure whose status does not name its cause.
func writeErrorCode(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorBody(code, msg))
}

// statusCallerGone is the status of a read whose caller closed the connection.
// Nobody receives it: it keeps such a read out of the server errors in the
// request log and the metrics. No standard code exists for this; 499 is the
// one common proxies log.
const statusCallerGone = 499

// ErrStopping ends the context of the reads that still run when the server
// stops. Unlike a caller that closed the connection, their callers still wait.
var ErrStopping = errors.New("the server is stopping; repeat the request")

// The texts of a failure whose details stay in the server's logs: they name
// tables, parsers and proxy addresses, which say nothing to the caller.
const (
	localFailureText    = "the server could not complete the request; its log has the reason"
	upstreamFailureText = "the request to x.com failed: x.com could not be reached, or its reply could not be read; the request log has the reason"
)

// notedError is an error with a note its caller needs even when the text of the
// error itself stays in the logs.
type notedError struct {
	note string
	err  error
}

func (e *notedError) Error() string { return e.note + ": " + e.err.Error() }

func (e *notedError) Unwrap() error { return e.err }

// sentinelStatuses maps the errors whose text is written for the caller to
// their status.
var sentinelStatuses = []struct {
	err    error
	status int
}{
	{xapi.ErrBadInput, http.StatusBadRequest},
	{xapi.ErrUserNotFound, http.StatusNotFound},
	{xapi.ErrNotFound, http.StatusNotFound},
	{xapi.ErrNoteRefused, http.StatusForbidden},
	{xapi.ErrDMRefused, http.StatusForbidden},
	{xapi.ErrConflict, http.StatusConflict},
	{ErrStopping, http.StatusServiceUnavailable},
}

// fail answers a request that failed on the caller's input or at x.com, and
// records the upstream status and the full error on the request for logging. An
// error of the server itself goes to failLocal.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	up := asUpstream(err)
	if ri := getReqInfo(r); ri != nil {
		ri.errMsg = err.Error()
		if up != nil {
			ri.upstreamStatus = &up.Status
		}
	}
	if up != nil {
		setRetryAfter(w, up.RetryAfter)
	}
	status, text := failure(err)
	writeErrorCode(w, status, failureCode(err, status), text)
}

// failureCode is the code of a failure that failure gave status. A status x.com
// answered does not name the cause here: its 401 is about the account's cookies,
// and "unauthorized" would tell the caller that its API key is bad.
func failureCode(err error, status int) string {
	if errors.Is(err, ErrStopping) {
		return codeStopping
	}
	if code, ok := statusCodes[status]; ok && (asUpstream(err) == nil || status == http.StatusTooManyRequests) {
		return code
	}
	return codeUpstream
}

// failure is the status and the text a caller gets for err. Upstream non-2xx
// statuses are mirrored (so callers see rate limits); a missing transaction id
// is a 400; a caller that closed the connection is statusCallerGone; a read the
// stopping server ended is a 503; anything else is a 502, with the text of err
// only when that is x.com's own report.
func failure(err error) (int, string) {
	for _, s := range sentinelStatuses {
		if errors.Is(err, s.err) {
			return s.status, err.Error()
		}
	}
	if up := asUpstream(err); up != nil {
		return upstreamStatus(up), err.Error()
	}
	if _, ok := errors.AsType[*xapi.TxRequiredError](err); ok {
		return http.StatusBadRequest, err.Error()
	}
	if _, ok := errors.AsType[*xapi.ReplyError](err); ok {
		return http.StatusBadGateway, err.Error()
	}
	if errors.Is(err, context.Canceled) {
		return statusCallerGone, "the caller closed the connection"
	}
	if noted, ok := errors.AsType[*notedError](err); ok {
		return http.StatusBadGateway, noted.note + ": " + upstreamFailureText
	}
	return http.StatusBadGateway, upstreamFailureText
}

// failLocal answers a request the server itself could not carry out, such as a
// failed database statement: a 500 without the reason, which goes to the server
// log and the request log.
func failLocal(w http.ResponseWriter, r *http.Request, err error) {
	recordErr(r, err)
	logging.Errorf(r.Context(), "server: %v", err)
	writeError(w, http.StatusInternalServerError, localFailureText)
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
