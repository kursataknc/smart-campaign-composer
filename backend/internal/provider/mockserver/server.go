package mockserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"smartcampaign/internal/provider"
)

const maxBody = 1 << 20

// Options configure a Server. Sleep is injected so tests never wait for real
// time; nil means a context-aware real sleep.
type Options struct {
	Seed       int64
	Rates      Rates
	Delay      time.Duration // how long a FaultDelay holds the response
	RetryAfter time.Duration // rendered as whole seconds, minimum 1
	Sleep      func(ctx context.Context, d time.Duration) error
}

type send struct {
	fingerprint string
	messageID   string
}

// entry is the per-key state. Failed attempts only advance attempt; a payload
// is pinned (accepted != nil) only once a send was actually accepted.
type entry struct {
	attempt  int
	accepted *send
}

// Server is the mock provider. All state sits behind one mutex that is never
// held across Sleep or network I/O.
type Server struct {
	opts Options

	mu       sync.Mutex
	keys     map[string]*entry
	accepted map[provider.Channel]int
	replays  int
	faults   map[FaultKind]int
}

func New(opts Options) *Server {
	if opts.Sleep == nil {
		opts.Sleep = realSleep
	}
	return &Server{
		opts:     opts,
		keys:     make(map[string]*entry),
		accepted: make(map[provider.Channel]int),
		faults:   make(map[FaultKind]int),
	}
}

func realSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sms", s.handleSend(provider.ChannelSMS))
	mux.HandleFunc("POST /v1/email", s.handleSend(provider.ChannelEmail))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("GET /stats", s.handleStats)
	return mux
}

type smsRequest struct {
	To   string `json:"to"`
	Body string `json:"body"`
}

type emailRequest struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

func (s *Server) handleSend(ch provider.Channel) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Idempotency-Key")
		msg, err := decode(ch, key, http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		fp := fingerprint(msg)

		s.mu.Lock()
		e := s.keys[key]
		if e == nil {
			e = &entry{}
			s.keys[key] = e
		}
		if e.accepted != nil {
			if e.accepted.fingerprint != fp {
				s.mu.Unlock()
				writeError(w, http.StatusUnprocessableEntity, "idempotency key was already used with a different message")
				return
			}
			s.replays++
			id := e.accepted.messageID
			s.mu.Unlock()
			w.Header().Set("Idempotent-Replay", "true")
			writeJSON(w, http.StatusOK, map[string]string{"message_id": id})
			return
		}
		e.attempt++
		fault := Decide(s.opts.Seed, s.opts.Rates, key, e.attempt)
		s.faults[fault.Kind]++
		switch fault.Kind {
		case FaultRateLimit:
			s.mu.Unlock()
			w.Header().Set("Retry-After", strconv.Itoa(s.retryAfterSeconds()))
			writeError(w, http.StatusTooManyRequests, "rate limited (injected)")
			return
		case FaultServerError:
			s.mu.Unlock()
			writeError(w, fault.Status, "server error (injected)")
			return
		}
		// FaultNone and FaultDelay: record first, so a delayed response whose
		// client gave up is a genuinely ambiguous send that a retry can replay.
		e.accepted = &send{fingerprint: fp, messageID: messageID(key)}
		s.accepted[ch]++
		id := e.accepted.messageID
		s.mu.Unlock()

		if fault.Kind == FaultDelay {
			if err := s.opts.Sleep(r.Context(), s.opts.Delay); err != nil {
				return // client went away; the send stays recorded
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"message_id": id})
	}
}

func (s *Server) retryAfterSeconds() int {
	sec := int(math.Ceil(s.opts.RetryAfter.Seconds()))
	if sec < 1 {
		sec = 1
	}
	return sec
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	out := map[string]any{
		"accepted": map[string]int{
			"sms":   s.accepted[provider.ChannelSMS],
			"email": s.accepted[provider.ChannelEmail],
		},
		"replays": s.replays,
		"faults": map[string]int{
			"rate_limit":   s.faults[FaultRateLimit],
			"server_error": s.faults[FaultServerError],
			"delay":        s.faults[FaultDelay],
		},
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// decode parses a strict request body and runs the shared message validation.
func decode(ch provider.Channel, key string, body io.Reader) (provider.Message, error) {
	if key == "" {
		return provider.Message{}, provider.ErrMissingIdempotencyKey
	}
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	m := provider.Message{Channel: ch, IdempotencyKey: key}
	switch ch {
	case provider.ChannelSMS:
		var req smsRequest
		if err := dec.Decode(&req); err != nil {
			return m, fmt.Errorf("invalid JSON: %w", err)
		}
		m.To, m.Body = req.To, req.Body
	default:
		var req emailRequest
		if err := dec.Decode(&req); err != nil {
			return m, fmt.Errorf("invalid JSON: %w", err)
		}
		m.To, m.Subject, m.Body = req.To, req.Subject, req.Body
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return m, errors.New("invalid JSON: trailing data after the request object")
	}
	return m, m.Validate()
}

func fingerprint(m provider.Message) string {
	h := sha256.New()
	for _, part := range []string{string(m.Channel), m.To, m.Subject, m.Body} {
		fmt.Fprintf(h, "%d:%s|", len(part), part) // length-prefixed, no ambiguity
	}
	return hex.EncodeToString(h.Sum(nil))
}

func messageID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "msg_" + hex.EncodeToString(sum[:])[:16]
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
