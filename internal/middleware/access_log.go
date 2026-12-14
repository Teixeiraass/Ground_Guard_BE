package middleware

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

// AccessLog writes one structured line per request without ever writing a
// secret.
//
// gin's default logger prints the raw URL, and some URLs are credentials:
// password-reset and email-verification links carry their one-time token in
// the query string, and a few routes carry one in the path (a sensor's QR
// token, a push token). Anyone who can read the logs could replay them.
//
// So the line shows the route as it was registered ("/devices/link/:qr_token")
// instead of the path that was requested, and never the query string.
// Health probes are not logged: they arrive every few seconds and say nothing.
func AccessLog(quiet ...string) gin.HandlerFunc {
	silent := make(map[string]struct{}, len(quiet))
	for _, route := range quiet {
		silent[route] = struct{}{}
	}
	return func(ctx *gin.Context) {
		start := time.Now()
		ctx.Next()

		if _, ok := silent[ctx.FullPath()]; ok {
			return
		}
		status := ctx.Writer.Status()
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		}
		slog.Log(ctx.Request.Context(), level, "request",
			slog.String("method", ctx.Request.Method),
			slog.String("route", loggedRoute(ctx)),
			slog.Int("status", status),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("client_ip", ctx.ClientIP()),
		)
	}
}

// loggedRoute is the route template for matched requests. Unmatched ones
// (404s, scanners) are logged by path only, cut to a sane length.
func loggedRoute(ctx *gin.Context) string {
	if route := ctx.FullPath(); route != "" {
		return route
	}
	const maxLen = 120
	path := ctx.Request.URL.Path
	if len(path) > maxLen {
		path = path[:maxLen] + "…"
	}
	return "(unmatched) " + path
}
