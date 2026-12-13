package middleware

import (
	"log"
	"time"

	"github.com/gin-gonic/gin"
)

// AccessLog writes one line per request without ever writing a secret.
//
// gin's default logger prints the raw URL, and some URLs are credentials:
// password-reset and email-verification links carry their one-time token in
// the query string, and a few routes carry one in the path (a sensor's QR
// token, a push token). Anyone who can read the logs could replay them.
//
// So the line shows the route as it was registered ("/devices/link/:qr_token")
// instead of the path that was requested, and never the query string.
func AccessLog() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		start := time.Now()
		ctx.Next()

		log.Printf("%s %s %d %s %s",
			ctx.Request.Method,
			loggedRoute(ctx),
			ctx.Writer.Status(),
			time.Since(start).Round(time.Microsecond),
			ctx.ClientIP(),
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
