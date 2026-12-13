package middleware

import (
	"regexp"

	"github.com/Teixeiraass/ground_guard_be/internal/logging"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// RequestIDHeader carries the ID in both directions: a proxy or client may
// send one, and the response always states the one that was used.
const RequestIDHeader = "X-Request-Id"

// An incoming ID is only reused when it looks like one. It ends up in logs
// and in a response header, so free text is never accepted.
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// RequestID gives every request an ID, returns it in the response and puts
// it in the request context, where the logger picks it up. With it, one
// user report ("this failed at 14:02") can be followed through every log
// line the request produced.
func RequestID() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		id := ctx.GetHeader(RequestIDHeader)
		if !requestIDPattern.MatchString(id) {
			id = uuid.NewString()
		}
		ctx.Header(RequestIDHeader, id)
		ctx.Request = ctx.Request.WithContext(logging.WithRequestID(ctx.Request.Context(), id))
		ctx.Next()
	}
}
