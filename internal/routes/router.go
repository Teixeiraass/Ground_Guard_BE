package routes

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"strings"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/middleware"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

type Options struct {
	TrustedProxies   string
	RateLimitEnabled bool
}

// limits holds the per-route rate limiters for the router being built.
type limits struct {
	login, register, oauth, refresh  gin.HandlerFunc
	resetRequest, resetConfirm       gin.HandlerFunc
	verifyEmail, verifyResend        gin.HandlerFunc
	deviceRegister, firmwareDownload gin.HandlerFunc
	supportSend, inviteAccept        gin.HandlerFunc
	whatsappCode, whatsappVerify     gin.HandlerFunc
}

func newLimits(enabled bool) limits {
	mk := func(every time.Duration, burst int) *middleware.RateLimiter {
		if !enabled {
			return middleware.Disabled()
		}
		return middleware.NewRateLimiter(every, burst)
	}
	return limits{
		login:            middleware.LimitByIP("login", mk(6*time.Second, 10)),
		register:         middleware.LimitByIP("register", mk(10*time.Minute, 5)),
		oauth:            middleware.LimitByIP("oauth", mk(3*time.Second, 20)),
		refresh:          middleware.LimitByIP("refresh", mk(2*time.Second, 30)),
		resetRequest:     middleware.LimitByIP("reset-request", mk(3*time.Minute, 5)),
		resetConfirm:     middleware.LimitByIP("reset-confirm", mk(90*time.Second, 10)),
		verifyEmail:      middleware.LimitByIP("verify-email", mk(90*time.Second, 10)),
		verifyResend:     middleware.LimitByUser("verify-resend", mk(20*time.Minute, 3)),
		deviceRegister:   middleware.LimitByIP("device-register", mk(2*time.Minute, 30)),
		firmwareDownload: middleware.LimitByIP("firmware", mk(2*time.Minute, 30)),
		supportSend:      middleware.LimitByUser("support-send", mk(6*time.Second, 10)),
		// Guessing codes: 10 tries, then one a minute.
		inviteAccept: middleware.LimitByUser("invite-accept", mk(time.Minute, 10)),
		// Each code is a paid message: 3, then one every 10 minutes.
		whatsappCode:   middleware.LimitByUser("whatsapp-code", mk(10*time.Minute, 3)),
		whatsappVerify: middleware.LimitByUser("whatsapp-verify", mk(time.Minute, 10)),
	}
}

var rl limits

func Setup(tokenMaker token.Maker, store db.Store, handlers Handlers, opts Options) *gin.Engine {
	// Not gin.Default(): its logger prints full URLs, and some of ours carry
	// one-time tokens. AccessLog logs the route template instead.
	router := gin.New()
	// Handlers pass *gin.Context where a context.Context is expected. With
	// the fallback it carries the request's own context, so a deadline, a
	// client that hung up or a server shutdown really cancels the work.
	router.ContextWithFallback = true
	router.Use(
		middleware.RequestID(),
		middleware.AccessLog(healthPath, readyPath),
		gin.Recovery(),
	)

	// Without this gin trusts X-Forwarded-For from anyone, so rate limits
	// and audit logs could be bypassed with a forged header.
	var proxies []string
	for _, p := range strings.Split(opts.TrustedProxies, ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	if len(proxies) == 0 && gin.Mode() == gin.ReleaseMode {
		log.Printf("WARNING: TRUSTED_PROXIES is empty in release mode. Behind a reverse proxy every client will share one IP: rate limits will throttle all users together.")
	}
	if err := router.SetTrustedProxies(proxies); err != nil {
		log.Printf("invalid TRUSTED_PROXIES %q: %v", opts.TrustedProxies, err)
		_ = router.SetTrustedProxies(nil)
	}

	// Probes are registered before the rate limiter and the timeout: an
	// orchestrator checking every few seconds must never be throttled.
	registerHealthRoutes(router, store)

	router.Use(
		middleware.SecurityHeaders(),
		middleware.LimitBody(),
		middleware.RequestTimeout(requestTimeout, longRunningRoutes...),
	)

	rl = newLimits(opts.RateLimitEnabled)
	globalLimit := middleware.Disabled()
	if opts.RateLimitEnabled {
		globalLimit = middleware.NewRateLimiter(200*time.Millisecond, 300)
	}
	router.Use(middleware.LimitByIP("global", globalLimit))

	router.Static("/uploads/profile", "./uploads/profile")
	router.Static("/uploads/qrcodes", "./uploads/qrcodes")

	// API docs only outside production (GIN_MODE=release).
	if gin.Mode() != gin.ReleaseMode {
		registerSwaggerRoutes(router)
	}
	registerV1Routes(router, tokenMaker, store, handlers)

	return router
}

const (
	healthPath = "/healthz"
	readyPath  = "/readyz"

	// requestTimeout bounds ordinary requests. It is well above the slowest
	// legitimate one (login: two bcrypt comparisons) and below the proxy's.
	requestTimeout = 30 * time.Second
	readyTimeout   = 2 * time.Second
)

// longRunningRoutes are exempt from requestTimeout: the websocket lives as
// long as the app is open, and firmware images take time on slow links.
var longRunningRoutes = []string{
	"/api/v1/ws",
	"/api/v1/admin/firmware",
	"/api/v1/firmware/:uuid/download",
}

// registerHealthRoutes exposes what an orchestrator or load balancer asks:
// "is the process up?" (liveness) and "can it serve traffic?" (readiness,
// which needs the database). Neither says anything about the system beyond
// a status, so both are public.
func registerHealthRoutes(router *gin.Engine, store db.Store) {
	router.GET(healthPath, func(ctx *gin.Context) {
		ctx.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	router.GET(readyPath, func(ctx *gin.Context) {
		pingCtx, cancel := context.WithTimeout(ctx.Request.Context(), readyTimeout)
		defer cancel()
		if err := store.Ping(pingCtx); err != nil {
			slog.ErrorContext(ctx.Request.Context(), "readiness check failed", slog.String("error", err.Error()))
			ctx.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
			return
		}
		ctx.JSON(http.StatusOK, gin.H{"status": "ready"})
	})
}

func registerSwaggerRoutes(router *gin.Engine) {
	router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
}
