package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/Teixeiraass/ground_guard_be/internal/logging"
	"github.com/gin-gonic/gin"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/handler"
	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/Teixeiraass/ground_guard_be/push"
	"github.com/Teixeiraass/ground_guard_be/util"

	"time"
	_ "time/tzdata"

	_ "github.com/lib/pq"

	_ "github.com/Teixeiraass/ground_guard_be/docs"
)

func init() {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err == nil {
		time.Local = loc
	}
}

// @title           Ground Guard API
// @version         1.0.0
// @description     API REST do Ground Guard, uma plataforma IoT para monitoramento, automação e operação de jardins e plantas.
// @description     O backend centraliza autenticação, vínculo de dispositivos, preferências e histórico de irrigação, comandos remotos, telemetria, conteúdos de suporte e relatórios operacionais.
// @description     O projeto foi estruturado como produto comercial: pensado para onboarding rápido de novos desenvolvedores, expansão por módulos e manutenção contínua em ambiente de produção.
// @termsOfService  https://groundguard.com/terms
// @contact.name    Guilherme Teixeira
// @contact.email   contato@groundguard.com
// @license.name    MIT
// @host            api-dev.ground-guard.com.br
// @BasePath        /api/v1
// @schemes         https
// @securityDefinitions.apikey BearerAuth
// @in              header
// @name            Authorization
// @description     Informe: Bearer {token}
func main() {
	logging.Setup(gin.Mode() == gin.ReleaseMode)
	if err := run(); err != nil {
		slog.Error("server stopped", slog.String("error", err.Error()))
		os.Exit(1)
	}
	slog.Info("server stopped cleanly")
}

// Connection pool bounds. Without them the pool grows with load until
// Postgres refuses connections, and idle ones are kept forever.
const (
	dbMaxOpenConns    = 25
	dbMaxIdleConns    = 10
	dbConnMaxLifetime = 30 * time.Minute
	dbStartupTimeout  = 10 * time.Second
)

func run() error {
	config, err := util.LoadConfig(".")
	if err != nil {
		return fmt.Errorf("cannot load config: %w", err)
	}

	// SIGTERM is what docker, systemd and Kubernetes send to stop a process.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, err := sql.Open(config.DBDriver, config.DBSource)
	if err != nil {
		return fmt.Errorf("cannot open database: %w", err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(dbMaxOpenConns)
	conn.SetMaxIdleConns(dbMaxIdleConns)
	conn.SetConnMaxLifetime(dbConnMaxLifetime)

	// sql.Open doesn't connect. Failing here, with a clear message, beats
	// failing on the first request.
	pingCtx, cancel := context.WithTimeout(ctx, dbStartupTimeout)
	defer cancel()
	if err := conn.PingContext(pingCtx); err != nil {
		return fmt.Errorf("cannot reach database: %w", err)
	}

	store := db.NewStore(conn)

	mqttClient, err := client.NewPahoClient(config)
	if err != nil {
		return fmt.Errorf("cannot connect to mqtt broker: %w", err)
	}
	defer mqttClient.Close()

	pushSender, err := push.NewFirebaseSender(config)
	if err != nil {
		return fmt.Errorf("cannot create push sender: %w", err)
	}

	server, err := handler.NewServer(config, store, mqttClient, pushSender)
	if err != nil {
		return fmt.Errorf("cannot create server: %w", err)
	}

	slog.Info("listening", slog.String("address", config.ServerAddress))
	if err := server.Start(ctx, config.ServerAddress); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
