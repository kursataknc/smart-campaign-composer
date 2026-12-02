// Command server runs the campaign API, the dispatcher worker, or both
// (-role api|worker|all, env SERVER_ROLE, default all). Shutdown order: stop
// claiming, let in-flight sends finish (up to SHUTDOWN_GRACE_SECONDS), end the
// event streams, stop HTTP, close the pool. A send that outlives the grace is
// recovered from its lease by the next process.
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
	"smartcampaign/internal/dispatch"
	"smartcampaign/internal/llm"
	"smartcampaign/internal/metrics"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	role := flag.String("role", os.Getenv("SERVER_ROLE"), "process role: api, worker or all (default all)")
	flag.Parse()
	if err := run(log, *role); err != nil {
		log.Error("server failed", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, roleFlag string) error {
	role, err := config.ParseRole(roleFlag)
	if err != nil {
		return err
	}
	cfg, err := config.LoadServer()
	if err != nil {
		return err
	}
	dcfg, err := config.LoadDispatch(role)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	poolCfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	poolCfg.MaxConns = int32(config.PoolSize(dcfg.WorkersPerChannel))
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	closePool := true
	defer func() {
		if closePool { // Close waits for every connection; a stuck in-flight send would hang it
			pool.Close()
		}
	}()

	clk := clock.Real{}
	var dispatcher *dispatch.Dispatcher
	if role.RunsWorker() {
		seed := dcfg.JitterSeed
		if seed == 0 {
			seed = time.Now().UnixNano()
		}
		// The HTTP client gives up a little before the context deadline, so the
		// deadline stays a backstop and the usual timeout is a classified provider error.
		sender := provider.NewHTTPSender(dcfg.ProviderURL, dcfg.SendTimeout*9/10)
		reapEvery := dcfg.Lease / 2
		if reapEvery > 5*time.Second {
			reapEvery = 5 * time.Second
		}
		dispatcher, err = dispatch.New(queue.New(pool, clk), sender, clk, dispatch.Config{
			Workers: dcfg.WorkersPerChannel, RatePerSec: dcfg.RatePerSec, Lease: dcfg.Lease, SendTimeout: dcfg.SendTimeout,
			IdlePoll: dcfg.IdlePoll, ReapEvery: reapEvery, SweepEvery: time.Second, Log: log,
			Policy: dispatch.Policy{MaxAttempts: dcfg.MaxAttempts, BackoffBase: dcfg.BackoffBase, BackoffMax: dcfg.BackoffMax},
		}, dispatch.NewJitter(seed), nil)
		if err != nil {
			return err
		}
	}
	var local func() dispatch.Stats
	if dispatcher != nil {
		local = dispatcher.Stats
	}
	metricsHandler := metrics.New(pool, clk, local)

	shutdownEvents := make(chan struct{})
	var handler http.Handler
	if role.RunsAPI() {
		llmCfg, err := config.LoadLLM()
		if err != nil {
			return err
		}
		model, err := llm.New(llmCfg, llm.NewPGRecorder(pool))
		if err != nil {
			return err
		}
		svc := campaign.NewService(campaign.Deps{Pool: pool, LLM: model, Clock: clk, Model: llmCfg.EffectiveModel()})
		handler = api.New(svc, pool.Ping, log, api.WithShutdown(shutdownEvents),
			api.WithEventsTiming(dcfg.EventsInterval, 15*time.Second), api.WithMetrics(metricsHandler))
		log.Info("llm configured", "llm", llmCfg)
	} else {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
			pctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := pool.Ping(pctx); err != nil {
				http.Error(w, `{"error":{"code":"unavailable","message":"Service unavailable."}}`, http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		})
		mux.Handle("GET /metrics", metricsHandler)
		handler = mux
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		// No WriteTimeout: SSE streams are long. Handlers set per-request write deadlines.
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()

	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	workerDone := make(chan struct{})
	if dispatcher != nil {
		go func() {
			defer close(workerDone)
			_ = dispatcher.Run(workerCtx)
		}()
	} else {
		close(workerDone)
	}
	log.Info("server listening", "addr", cfg.Addr, "role", role)

	select {
	case err := <-errc:
		stopWorker()
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down: no new claims")
	stopWorker()
	var result error
	select {
	case <-workerDone:
	case <-time.After(dcfg.ShutdownGrace):
		closePool = false
		result = fmt.Errorf("in-flight sends did not finish within %s; their leases will be recovered", dcfg.ShutdownGrace)
	}
	close(shutdownEvents)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		closePool = false
		return errors.Join(result, err)
	}
	if result == nil {
		log.Info("server stopped")
	}
	return result
}
