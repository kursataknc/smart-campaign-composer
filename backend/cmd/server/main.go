// Command server runs the campaign API. Only the api role exists in Phase 5;
// the dispatcher worker role arrives in Phase 6.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/api"
	"smartcampaign/internal/campaign"
	"smartcampaign/internal/clock"
	"smartcampaign/internal/config"
	"smartcampaign/internal/llm"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	role := flag.String("role", "api", "process role: api (worker arrives in Phase 6)")
	flag.Parse()
	if err := run(log, *role); err != nil {
		log.Error("server failed", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, role string) error {
	if role != "api" {
		return fmt.Errorf("unknown role %q: only \"api\" exists until Phase 6", role)
	}
	cfg, err := config.LoadServer()
	if err != nil {
		return err
	}
	llmCfg, err := config.LoadLLM()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()
	model, err := llm.New(llmCfg, llm.NewPGRecorder(pool))
	if err != nil {
		return err
	}
	svc := campaign.NewService(campaign.Deps{Pool: pool, LLM: model, Clock: clock.Real{}, Model: llmCfg.Model})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.New(svc, pool.Ping, log),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		// No WriteTimeout: SSE streams are long. Handlers set per-request write deadlines.
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("server listening", "addr", cfg.Addr, "role", role, "llm", llmCfg)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("server stopped")
	return nil
}
