package middleware

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestTimeout bounds how long a request may keep working. The deadline
// travels in the request context, so database queries and outbound calls
// made with it are cancelled when it passes (or when the client goes away),
// instead of piling up behind a slow dependency.
//
// Routes whose work is legitimately long are listed in exempt by their
// registered path: the websocket and firmware transfers.
func RequestTimeout(limit time.Duration, exempt ...string) gin.HandlerFunc {
	skip := make(map[string]struct{}, len(exempt))
	for _, route := range exempt {
		skip[route] = struct{}{}
	}
	return func(ctx *gin.Context) {
		if _, ok := skip[ctx.FullPath()]; ok {
			ctx.Next()
			return
		}
		deadline, cancel := context.WithTimeout(ctx.Request.Context(), limit)
		defer cancel()
		ctx.Request = ctx.Request.WithContext(deadline)
		ctx.Next()
	}
}
