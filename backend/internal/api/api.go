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
}

// New returns the router. ping checks the database for /healthz.
func New(svc *campaign.Service, ping func(context.Context) error, log *slog.Logger) http.Handler {
	s := &Server{svc: svc, ping: ping, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("POST /campaigns", s.createCampaign)
	mux.HandleFunc("GET /campaigns/{id}", s.getCampaign)
	mux.HandleFunc("PUT /campaigns/{id}/content", s.editContent)
	mux.HandleFunc("POST /campaigns/{id}/content/stream", s.streamContent)
	mux.HandleFunc("POST /campaigns/{id}/approve", s.approve)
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
