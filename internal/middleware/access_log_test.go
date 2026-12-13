package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Teixeiraass/ground_guard_be/internal/logging"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func captureAccessLog(t *testing.T, method, target string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(logging.New(&out, true))
	t.Cleanup(func() { slog.SetDefault(previous) })

	router := gin.New()
	router.Use(RequestID(), AccessLog("/healthz"))
	ok := func(ctx *gin.Context) { ctx.Status(http.StatusOK) }
	router.GET("/api/v1/reset-password", ok)
	router.GET("/api/v1/verify-email", ok)
	router.PUT("/api/v1/devices/link/:qr_token", ok)
	router.DELETE("/api/v1/push-tokens/:token", ok)
	router.GET("/healthz", ok)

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
		require.Contains(t, line, `"status":200`)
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
	require.Contains(t, line, `"status":404`)
	require.NotContains(t, line, "x=secret")
	require.Less(t, len(line), 400)
}

// Log collectors index JSON: every request line must be one valid object
// carrying the fields used to search and alert.
func TestAccessLogIsStructuredAndCarriesTheRequestID(t *testing.T) {
	line := captureAccessLog(t, http.MethodGet, "/api/v1/verify-email?token=abc")

	var entry map[string]any
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(line)), &entry))
	require.Equal(t, "request", entry["msg"])
	require.Equal(t, "GET", entry["method"])
	require.Equal(t, "/api/v1/verify-email", entry["route"])
	require.EqualValues(t, 200, entry["status"])
	require.Contains(t, entry, "duration_ms")
	require.Regexp(t, `^[A-Za-z0-9_-]{8,64}$`, entry["request_id"])
}

func TestAccessLogSkipsHealthProbes(t *testing.T) {
	require.Empty(t, captureAccessLog(t, http.MethodGet, "/healthz"))
}

func TestRequestIDIsReturnedAndOnlyWellFormedOnesAreReused(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequestID())
	router.GET("/x", func(ctx *gin.Context) {
		ctx.String(http.StatusOK, logging.RequestID(ctx.Request.Context()))
	})

	call := func(sent string) (header, body string) {
		request := httptest.NewRequest(http.MethodGet, "/x", nil)
		if sent != "" {
			request.Header.Set(RequestIDHeader, sent)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder.Header().Get(RequestIDHeader), recorder.Body.String()
	}

	header, body := call("")
	require.NotEmpty(t, header)
	require.Equal(t, header, body, "handlers see the same ID the client gets")

	header, _ = call("trace-12345678")
	require.Equal(t, "trace-12345678", header, "a proxy's ID is kept")

	// Free text would land in logs and in a response header.
	for _, bad := range []string{"short", "has spaces in it", "new\nline-injection", strings.Repeat("a", 65)} {
		header, _ = call(bad)
		require.NotEqual(t, bad, header)
		require.Regexp(t, `^[A-Za-z0-9_-]{8,64}$`, header)
	}
}

func TestRequestTimeoutPutsADeadlineOnTheRequestExceptExemptRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequestTimeout(50*time.Millisecond, "/ws"))
	hasDeadline := func(ctx *gin.Context) {
		_, ok := ctx.Request.Context().Deadline()
		ctx.String(http.StatusOK, "%t", ok)
	}
	router.GET("/work", hasDeadline)
	router.GET("/ws", hasDeadline)
	router.GET("/slow", func(ctx *gin.Context) {
		select {
		case <-ctx.Request.Context().Done():
			ctx.String(http.StatusGatewayTimeout, "cancelled")
		case <-time.After(2 * time.Second):
			ctx.String(http.StatusOK, "finished")
		}
	})

	get := func(path string) string {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder.Body.String()
	}
	require.Equal(t, "true", get("/work"))
	require.Equal(t, "false", get("/ws"), "long-lived routes are exempt")
	require.Equal(t, "cancelled", get("/slow"), "work past the deadline is cancelled")
}
