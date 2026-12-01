package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MaxRetryAfter caps a provider-supplied Retry-After so a hostile or broken
// header can neither sleep a worker for years nor overflow time.Duration.
const MaxRetryAfter = 5 * time.Minute

const maxResponseBytes = 64 << 10

// HTTPSender is the real Sender: it talks to the provider (or the mock) over HTTP.
type HTTPSender struct {
	baseURL string
	client  *http.Client
}

var _ Sender = (*HTTPSender)(nil)

// NewHTTPSender returns a Sender for the provider at baseURL. timeout bounds
// each request, including reading the response body.
func NewHTTPSender(baseURL string, timeout time.Duration) *HTTPSender {
	return &HTTPSender{
		baseURL: strings.TrimRight(baseURL, "/"),
		client: &http.Client{
			Timeout: timeout,
			// Never follow redirects: a 307/308 would re-POST the message and its
			// Idempotency-Key to whatever address the response names, and a 301/302
			// would turn it into a GET. A 3xx is returned as is and classified
			// as a permanent error (misconfigured base URL).
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type wireRequest struct {
	To      string `json:"to"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body"`
}

func (h *HTTPSender) Send(ctx context.Context, m Message) (Result, error) {
	if err := m.Validate(); err != nil {
		return Result{}, err
	}
	payload, err := json.Marshal(wireRequest{To: m.To, Subject: m.Subject, Body: m.Body})
	if err != nil {
		return Result{}, fmt.Errorf("provider: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/v1/"+string(m.Channel), bytes.NewReader(payload))
	if err != nil {
		return Result{}, fmt.Errorf("provider: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", m.IdempotencyKey)

	resp, err := h.client.Do(req)
	if err != nil {
		return Result{}, h.transportError(ctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return Result{}, h.transportError(ctx, err)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var ok struct {
			MessageID string `json:"message_id"`
		}
		if err := json.Unmarshal(body, &ok); err != nil || ok.MessageID == "" {
			// The provider may have accepted the send; retrying with the same
			// idempotency key is safe, so treat it as transient.
			return Result{}, &Error{Kind: KindTransient, Status: resp.StatusCode, Err: ErrMalformedResponse}
		}
		return Result{ProviderMessageID: ok.MessageID, Replayed: resp.Header.Get("Idempotent-Replay") == "true"}, nil
	}

	pe := &Error{Status: resp.StatusCode, Err: errors.New(errorText(resp.StatusCode, body))}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		pe.Kind = KindRateLimited
		pe.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	case resp.StatusCode >= 500:
		pe.Kind = KindTransient
	default:
		pe.Kind = KindPermanent
	}
	return Result{}, pe
}

// transportError decides by ctx.Err(), not by errors.Is(err, DeadlineExceeded):
// that is true both for the client timeout and for the caller's own deadline.
func (h *HTTPSender) transportError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("provider: send: %w", ctxErr)
	}
	return &Error{Kind: KindTransient, Err: err}
}

// parseRetryAfter reads integer seconds. Anything unusable is 0 ("unknown",
// the dispatcher falls back to its own backoff). The cap is applied to the
// seconds before the multiplication so the result can never overflow.
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || secs <= 0 {
		return 0
	}
	if maxSecs := int64(MaxRetryAfter / time.Second); secs > maxSecs {
		secs = maxSecs
	}
	return time.Duration(secs) * time.Second
}

func errorText(status int, body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return http.StatusText(status)
}
