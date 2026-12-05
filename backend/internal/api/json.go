package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"smartcampaign/internal/llm"
)

// maxBody bounds every request body.
const maxBody = 64 << 10

// writeDeadline covers one request that may make two model calls.
const writeDeadline = 3 * time.Minute

type apiError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	CampaignID string `json:"campaign_id,omitempty"`
	Reason     string `json:"reason,omitempty"` // brief_unsupported only: the model's words
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		status, b = http.StatusInternalServerError, []byte(`{"error":{"code":"internal","message":"`+messages["internal"]+`"}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

func writeCode(w http.ResponseWriter, status int, code, campaignID string) {
	writeError(w, status, apiError{Code: code, CampaignID: campaignID})
}

// writeError fills in the fixed message of the code.
func writeError(w http.ResponseWriter, status int, e apiError) {
	e.Message = messages[e.Code]
	writeJSON(w, status, map[string]apiError{"error": e})
}

// fail answers an error with its fixed code and logs the class, never model
// text. campaignID is added to the body when a draft exists.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error, campaignID string) {
	status, code := problem(err)
	if status == 0 {
		s.log.Debug("client went away", "route", r.Pattern)
		return
	}
	s.logProblem(r, err, status, code, campaignID)
	e := apiError{Code: code, CampaignID: campaignID}
	var u *llm.UnsupportedError
	if errors.As(err, &u) {
		e.Reason = u.Reason
	}
	writeError(w, status, e)
}

// logProblem logs the class of a failure. Text of model-related errors is never
// logged; an internal error's text is quoted and cut so it stays one line.
func (s *Server) logProblem(r *http.Request, err error, status int, code, campaignID string) {
	attrs := []any{"route", r.Pattern, "status", status, "code", code}
	if campaignID != "" {
		attrs = append(attrs, "campaign_id", campaignID)
	}
	if code == "internal" && !isLLM(err) {
		attrs = append(attrs, "err", clip(strconv.Quote(err.Error()), 300))
	}
	level := slog.LevelInfo
	if status >= 500 {
		level = slog.LevelError
	}
	s.log.Log(r.Context(), level, "request failed", attrs...)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// decodeJSON reads exactly one JSON object into dst: bounded size, JSON content
// type, no unknown fields, nothing after the object. With optional, an empty
// body is accepted and leaves dst untouched.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, optional bool) (int, string) {
	if optional && r.ContentLength == 0 {
		return 0, ""
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return http.StatusUnsupportedMediaType, "unsupported_media_type"
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return http.StatusRequestEntityTooLarge, "body_too_large"
		}
		return http.StatusBadRequest, "invalid_request"
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return http.StatusRequestEntityTooLarge, "body_too_large"
		}
		return http.StatusBadRequest, "invalid_request"
	}
	return 0, ""
}

func extendDeadline(w http.ResponseWriter) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeDeadline))
}
