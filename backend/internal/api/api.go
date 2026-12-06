// Package api is the HTTP layer of the campaign service: strict JSON in, one
// error format out, and no path by which model text or an internal error
// string can reach a client.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"smartcampaign/internal/campaign"
)

// Server holds the handlers' dependencies.
type Server struct {
	svc  *campaign.Service
	ping func(context.Context) error
	log  *slog.Logger

	shutdown  <-chan struct{} // closed when the process is shutting down; ends event streams
	poll      time.Duration   // events: how often the snapshot is read
	heartbeat time.Duration   // events: idle keep-alive comment period
	metrics   http.Handler
}

// Option customises New.
type Option func(*Server)

// WithShutdown ends every live events stream when ch is closed. http.Server's
// Shutdown does not cancel handler contexts, so without this an open stream
// would hold the shutdown until its timeout.
func WithShutdown(ch <-chan struct{}) Option { return func(s *Server) { s.shutdown = ch } }

// WithEventsTiming sets how often an events stream reads the database and how
// often it sends a keep-alive comment while nothing changes.
func WithEventsTiming(poll, heartbeat time.Duration) Option {
	return func(s *Server) { s.poll, s.heartbeat = poll, heartbeat }
}

// WithMetrics serves h at GET /metrics.
func WithMetrics(h http.Handler) Option { return func(s *Server) { s.metrics = h } }

// New returns the router. ping checks the database for /healthz.
func New(svc *campaign.Service, ping func(context.Context) error, log *slog.Logger, opts ...Option) http.Handler {
	s := &Server{svc: svc, ping: ping, log: log, poll: 500 * time.Millisecond, heartbeat: 15 * time.Second}
	for _, o := range opts {
		o(s)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /campaigns", s.listCampaigns)
	mux.HandleFunc("POST /campaigns", s.createCampaign)
	mux.HandleFunc("GET /campaigns/{id}", s.getCampaign)
	mux.HandleFunc("PUT /campaigns/{id}/content", s.editContent)
	mux.HandleFunc("POST /campaigns/{id}/content/stream", s.streamContent)
	mux.HandleFunc("POST /campaigns/{id}/approve", s.approve)
	mux.HandleFunc("POST /campaigns/{id}/cancel", s.cancel)
	mux.HandleFunc("GET /campaigns/{id}/events", s.events)
	mux.HandleFunc("GET /campaigns/{id}/repeats", s.repeats)
	mux.HandleFunc("GET /campaigns/{id}/messages/failed", s.failedMessages)
	mux.HandleFunc("POST /campaigns/{id}/retry-failed", s.retryFailed)
	if s.metrics != nil {
		mux.Handle("GET /metrics", s.metrics)
	}
	return mux
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.ping(ctx); err != nil {
		s.log.Error("health check failed")
		writeCode(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
