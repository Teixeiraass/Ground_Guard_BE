// Package logging configures the process-wide logger.
//
// Everything is written through log/slog. In release mode each line is a
// JSON object, which is what log collectors index; in development it stays
// human readable. Code that still calls the standard "log" package is
// routed through the same handler, so there is one format, not two.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
)

type contextKey struct{}

// WithRequestID returns a context carrying the request's ID, so anything
// logged with that context can be tied back to the request.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// RequestID returns the ID stored by WithRequestID, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}

// Setup installs the default logger and returns it.
func Setup(release bool) *slog.Logger {
	logger := New(os.Stdout, release)
	slog.SetDefault(logger)
	return logger
}

// New builds a logger writing to w: JSON in release mode, text otherwise.
func New(w io.Writer, release bool) *slog.Logger {
	var handler slog.Handler
	if release {
		handler = slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})
	} else {
		handler = slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})
	}
	return slog.New(requestIDHandler{handler})
}

// requestIDHandler adds request_id to every record logged with a context
// that carries one, so call sites don't have to remember to.
type requestIDHandler struct{ slog.Handler }

func (h requestIDHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := RequestID(ctx); id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, record)
}

func (h requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestIDHandler) WithGroup(name string) slog.Handler {
	return requestIDHandler{h.Handler.WithGroup(name)}
}
