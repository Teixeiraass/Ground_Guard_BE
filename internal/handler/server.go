package handler

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strings"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/middleware"
	appoauth "github.com/Teixeiraass/ground_guard_be/internal/oauth"
	"github.com/Teixeiraass/ground_guard_be/internal/routes"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/Teixeiraass/ground_guard_be/internal/session"
	"github.com/Teixeiraass/ground_guard_be/internal/weather"
	"github.com/Teixeiraass/ground_guard_be/internal/worker"
	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/Teixeiraass/ground_guard_be/mqtt/dynsec"
	"github.com/Teixeiraass/ground_guard_be/mqtt/subscriber"
	"github.com/Teixeiraass/ground_guard_be/push"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/Teixeiraass/ground_guard_be/websocket"
	"github.com/Teixeiraass/ground_guard_be/whatsapp"
	"github.com/gin-gonic/gin"
)

type Server struct {
	config                  util.Config
	store                   db.Store
	tokenMaker              token.Maker
	sessions                *session.Manager
	oauthService            *appoauth.Service
	mqttClient              client.Client
	router                  *gin.Engine
	Hub                     *websocket.Hub
	WSHandler               *websocket.Handler
	DeviceService           service.DeviceService
	ControllerDeviceService service.ControllerDeviceService
	UserService             service.UserService
	IrrigationService       service.IrrigationService
	ContentService          service.ContentService
	NotificationService     service.NotificationService
	DeviceGroupService      service.DeviceGroupService
	SupportService          service.SupportService
	SoilHealthService       service.SoilHealthService
	FirmwareService         service.FirmwareService
	MemberService           service.MemberService
	WhatsappService         service.WhatsappService
	loginAccountLimiter     *middleware.RateLimiter
	resetAccountLimiter     *middleware.RateLimiter
	weather                 *weatherProxy
	// background holds the periodic jobs. Building a server starts none of
	// them: they run from StartBackground until its context ends.
	background *worker.Group
}

func NewServer(config util.Config, store db.Store, mqttClient client.Client, pushSender push.Sender) (*Server, error) {
	tokenMaker, err := token.NewPasetoMaker(config.TokenSymmetricKey)
	if err != nil {
		return nil, fmt.Errorf("cannot create token maker: %w", err)
	}

	hub := websocket.NewHub()
	go hub.Run()

	whatsappSender := whatsapp.New(whatsapp.Config{
		Token:         config.WhatsappToken,
		PhoneNumberID: config.WhatsappPhoneNumberID,
		AlertTemplate: config.WhatsappAlertTemplate,
		CodeTemplate:  config.WhatsappCodeTemplate,
	})
	notificationService := service.NewNotificationService(store, hub, pushSender, service.WithWhatsapp(whatsappSender))
	var firmwareVerifyKey *ecdsa.PublicKey
	if config.FirmwareVerifyKeyFile != "" {
		firmwareVerifyKey, err = util.LoadFirmwareVerifyKey(config.FirmwareVerifyKeyFile)
		if err != nil {
			return nil, fmt.Errorf("cannot load firmware verification key: %w", err)
		}
	} else {
		log.Println("FIRMWARE_SIGNING_PUBLIC_KEY_FILE not set: firmware publishing is disabled")
	}
	mqttCredentials := dynsec.NewManager(mqttClient)
	firmwareService := service.NewFirmwareService(store, mqttClient, hub, notificationService, config.FirmwareStorageDir, firmwareVerifyKey)

	if config.MQTTEnabled {
		sub := subscriber.NewTelemetrySubscriber(mqttClient, store, hub)
		sub.SetOtaEventHandler(firmwareService)

		if err := sub.Start(); err != nil {
			return nil, err
		}
	}

	wsHandler := websocket.NewHandler(hub, strings.Split(config.AllowedOrigins, ","))

	irrigationService := service.NewIrrigationService(store, mqttClient, notificationService,
		service.WithRainChecker(weather.New(config.OpenWeatherAPIKey)))

	server := &Server{
		config:                  config,
		store:                   store,
		tokenMaker:              tokenMaker,
		sessions:                session.NewManager(store, tokenMaker, config),
		oauthService:            appoauth.NewService(config),
		mqttClient:              mqttClient,
		Hub:                     hub,
		WSHandler:               wsHandler,
		DeviceService:           service.NewDeviceService(store, mqttCredentials),
		ControllerDeviceService: service.NewControllerDeviceServiceWithCredentials(store, mqttClient, mqttCredentials),
		UserService:             service.NewUserService(store, tokenMaker, config, mqttCredentials),
		IrrigationService:       irrigationService,
		ContentService:          service.NewContentService(store),
		NotificationService:     notificationService,
		DeviceGroupService:      service.NewDeviceGroupService(store, irrigationService),
		SupportService:          service.NewSupportService(store, hub, notificationService),
		SoilHealthService:       service.NewSoilHealthService(store),
		FirmwareService:         firmwareService,
		MemberService:           service.NewMemberService(store),
		WhatsappService:         service.NewWhatsappService(store, whatsappSender),
		loginAccountLimiter:     middleware.Disabled(),
		resetAccountLimiter:     middleware.Disabled(),
		weather:                 newWeatherProxy(config.OpenWeatherAPIKey),
		background: worker.NewGroup(
			worker.IrrigationTimeout(store),
			worker.FirmwareUpdate(firmwareService),
			worker.IrrigationSchedule(irrigationService),
			worker.AutomaticIrrigation(irrigationService),
			worker.DeviceAlerts(service.NewDeviceAlertService(store, notificationService)),
		),
	}
	if config.RateLimitEnabled {
		server.loginAccountLimiter = middleware.NewRateLimiter(time.Minute, 5)
		server.resetAccountLimiter = middleware.NewRateLimiter(20*time.Minute, 3)
	}

	server.router = routes.Setup(server.tokenMaker, server.store, server, routes.Options{
		TrustedProxies:   config.TrustedProxies,
		RateLimitEnabled: config.RateLimitEnabled,
	})

	return server, nil
}

// HTTPHandler exposes the router so tests can serve the real API in-process.
func (server *Server) HTTPHandler() http.Handler {
	return server.router
}

// StartBackground runs the periodic jobs (irrigation timeouts and schedules,
// firmware maintenance) until ctx is cancelled. Start calls it; it is
// separate for callers that serve the router themselves, like the
// end-to-end tests.
func (server *Server) StartBackground(ctx context.Context) {
	server.background.Start(ctx)
}

// shutdownGrace is how long in-flight requests get to finish once a stop
// was requested. Deploys send SIGTERM and wait; this must fit in that wait.
const shutdownGrace = 20 * time.Second

// Start serves until ctx is cancelled, then shuts down gracefully: the
// listener closes at once (no new requests) and the ones already running
// get shutdownGrace to finish, instead of being cut mid-response.
//
// The server has explicit timeouts: gin's Run() has none, which lets slow
// clients hold connections open indefinitely (slowloris). WriteTimeout is
// omitted because the websocket route keeps long-lived connections.
func (server *Server) Start(ctx context.Context, address string) error {
	server.StartBackground(ctx)
	// However Start returns, the jobs have been told to stop (ctx) or will
	// be when the process exits; wait for the passes in flight.
	defer func() {
		if ctx.Err() != nil {
			server.background.Wait()
		}
	}()

	httpServer := &http.Server{
		Addr:              address,
		Handler:           server.router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.ListenAndServe() }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	slog.Info("shutdown requested, draining in-flight requests", slog.Duration("grace", shutdownGrace))
	drainCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := httpServer.Shutdown(drainCtx); err != nil {
		// Websockets and anything still running past the grace period.
		_ = httpServer.Close()
		return fmt.Errorf("graceful shutdown incomplete: %w", err)
	}
	return nil
}
