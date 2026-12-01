// Command mockprovider runs the fake SMS/email provider: seeded 5xx, 429 with
// Retry-After and slow responses, plus Idempotency-Key replay. It needs no database.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"smartcampaign/internal/config"
	"smartcampaign/internal/provider/mockserver"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("mockprovider failed", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.LoadMockProvider()
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: mockserver.New(mockserver.Options{
			Seed:       cfg.Seed,
			Rates:      mockserver.Rates{RateLimit: cfg.RateLimit, ServerError: cfg.ServerError, Delay: cfg.Delay},
			Delay:      cfg.DelayDuration,
			RetryAfter: cfg.RetryAfter,
		}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("mockprovider listening", "addr", cfg.Addr, "seed", cfg.Seed,
		"rate_limit", cfg.RateLimit, "server_error", cfg.ServerError, "delay", cfg.Delay,
		"delay_ms", cfg.DelayDuration.Milliseconds(), "retry_after_s", int(cfg.RetryAfter.Seconds()))

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("mockprovider stopped")
	return nil
}
