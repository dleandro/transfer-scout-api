// Command api serves the Transfer Scout REST API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dleandro/transfer-scout-api/internal/api"
	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/billing"
	"github.com/dleandro/transfer-scout-api/internal/config"
	"github.com/dleandro/transfer-scout-api/internal/db"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

// minAuthJWTSecretLength keeps HS256 session tokens unforgeable: ParseToken
// already pins the algorithm to HMAC, so secret entropy is the only lever
// against brute-forcing it.
const minAuthJWTSecretLength = 32

func validateAuthSecret(secret string) error {
	if secret == "" {
		return errors.New("AUTH_JWT_SECRET is required")
	}
	if len(secret) < minAuthJWTSecretLength {
		return fmt.Errorf("AUTH_JWT_SECRET must be at least %d characters", minAuthJWTSecretLength)
	}
	return nil
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "error", err)
		os.Exit(1)
	}
	// AuthJWTSecret/GoogleClientID aren't validated in config.Load() since
	// the worker binaries share it and never need them — cmd/api fails
	// fast on them here instead, same spirit as DatabaseURL.
	if err := validateAuthSecret(cfg.AuthJWTSecret); err != nil {
		slog.Error("config", "error", err)
		os.Exit(1)
	}
	if cfg.GoogleClientID == "" {
		slog.Error("config", "error", "GOOGLE_CLIENT_ID is required")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("db", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	googleVerifier, err := auth.NewGoogleVerifier(ctx, cfg.GoogleClientID)
	if err != nil {
		slog.Error("auth", "error", err)
		os.Exit(1)
	}

	srv := api.NewServer(store.New(pool), cfg.AuthJWTSecret, googleVerifier)
	if cfg.PaddleAPIKey != "" && cfg.PaddleWebhookSecret != "" {
		sandbox := cfg.PaddleEnvironment != "live"
		srv.WithBilling(api.BillingConfig{
			Client:        billing.NewClient(cfg.PaddleAPIKey, sandbox),
			WebhookSecret: cfg.PaddleWebhookSecret,
			Prices: map[string]string{
				"monthly": cfg.PaddlePriceMonthly,
				"yearly":  cfg.PaddlePriceYearly,
			},
		})
		slog.Info("api: billing enabled", "sandbox", sandbox)
	} else {
		slog.Info("api: billing disabled (PADDLE_API_KEY or PADDLE_WEBHOOK_SECRET unset)")
	}

	httpServer := &http.Server{
		Addr:    ":" + cfg.APIPort,
		Handler: srv.Router(),
	}

	go func() {
		slog.Info("api: listening", "port", cfg.APIPort)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("api: serve", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		slog.Error("api: shutdown", "error", err)
	}
	slog.Info("api: stopped")
}
