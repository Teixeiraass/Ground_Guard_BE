package middleware

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func captureAccessLog(t *testing.T, method, target string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var out bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(previous) })

	router := gin.New()
	router.Use(AccessLog())
	ok := func(ctx *gin.Context) { ctx.Status(http.StatusOK) }
	router.GET("/api/v1/reset-password", ok)
	router.GET("/api/v1/verify-email", ok)
	router.PUT("/api/v1/devices/link/:qr_token", ok)
	router.DELETE("/api/v1/push-tokens/:token", ok)

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, target, nil))
	return out.String()
}

// The one-time links are credentials: they must never reach the logs.
func TestAccessLogNeverWritesQueryStrings(t *testing.T) {
	const secret = "Qm9hIHRlbnRhdGl2YSE-reset-token"

	for _, target := range []string{
		"/api/v1/reset-password?token=" + secret,
		"/api/v1/verify-email?token=" + secret,
	} {
		line := captureAccessLog(t, http.MethodGet, target)
		require.NotContains(t, line, secret)
		require.NotContains(t, line, "token=")
		require.Contains(t, line, strings.SplitN(target, "?", 2)[0])
		require.Contains(t, line, "200")
	}
}

func TestAccessLogShowsTheRouteNotThePathSecrets(t *testing.T) {
	line := captureAccessLog(t, http.MethodPut, "/api/v1/devices/link/s3cr3tQrT0ken?controller_uuid=abc")
	require.NotContains(t, line, "s3cr3tQrT0ken")
	require.Contains(t, line, "/api/v1/devices/link/:qr_token")

	line = captureAccessLog(t, http.MethodDelete, "/api/v1/push-tokens/fcm-device-token-123")
	require.NotContains(t, line, "fcm-device-token-123")
	require.Contains(t, line, "/api/v1/push-tokens/:token")
}

func TestAccessLogKeepsUnmatchedRequestsVisibleButBounded(t *testing.T) {
	line := captureAccessLog(t, http.MethodGet, "/wp-admin/"+strings.Repeat("a", 500)+"?x=secret")
	require.Contains(t, line, "(unmatched) /wp-admin/")
	require.Contains(t, line, "404")
	require.NotContains(t, line, "x=secret")
	require.Less(t, len(line), 300)
}
