// Package logging writes the server log: one key=value line per event, with a
// level and, for an event of a request, the id its reply carries in
// X-Request-Id.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
)

// RequestIDKey is the log field that holds the id of a request.
const RequestIDKey = "request_id"

type contextKey struct{}

// Setup sends the server log to out. The standard library reports on its own,
// such as net/http about a failed TLS handshake; those lines become warnings.
func Setup(out io.Writer) {
	slog.SetLogLoggerLevel(slog.LevelWarn)
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
}

// WithRequestID returns a copy of ctx whose log lines name the request id.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// RequestID returns the request id of ctx, or "" outside a request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}

// Infof logs an event of normal work. ctx only names the request.
func Infof(ctx context.Context, format string, args ...any) {
	write(ctx, slog.LevelInfo, fmt.Sprintf(format, args...))
}

// Warnf logs a problem the server worked around or the caller caused, such as a
// client that left before its reply was written.
func Warnf(ctx context.Context, format string, args ...any) {
	write(ctx, slog.LevelWarn, fmt.Sprintf(format, args...))
}

// Errorf logs a failure the operator has to look at.
func Errorf(ctx context.Context, format string, args ...any) {
	write(ctx, slog.LevelError, fmt.Sprintf(format, args...))
}

func write(ctx context.Context, level slog.Level, msg string) {
	var attrs []slog.Attr
	if id := RequestID(ctx); id != "" {
		attrs = append(attrs, slog.String(RequestIDKey, id))
	}
	slog.LogAttrs(ctx, level, msg, attrs...)
}
