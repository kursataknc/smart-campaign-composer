package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PGRecorder writes audit records to the llm_calls table.
type PGRecorder struct {
	pool *pgxpool.Pool
}

// NewPGRecorder returns a Recorder backed by pool.
func NewPGRecorder(pool *pgxpool.Pool) *PGRecorder { return &PGRecorder{pool: pool} }

// Record implements Recorder. raw_response is always a JSON object holding the
// model text as a string, so malformed or cut-off answers are stored as they
// arrived. jsonb cannot hold NUL, and invalid UTF-8 would be rewritten by the
// encoder, so those are replaced and the row says so ("sanitized": true).
func (r *PGRecorder) Record(ctx context.Context, rec CallRecord) error {
	text, changed := strings.ToValidUTF8(strings.ReplaceAll(rec.RawResponse, "\x00", "�"), "�"), false
	changed = text != rec.RawResponse
	raw := map[string]any{"tool_input": text}
	if changed {
		raw["sanitized"] = true
	}
	rawJSON, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("llm: encode raw response: %w", err)
	}
	errs := rec.ValidationErrors
	if errs == nil {
		errs = []string{}
	}
	errsJSON, err := json.Marshal(errs)
	if err != nil {
		return fmt.Errorf("llm: encode validation errors: %w", err)
	}
	var campaign *string
	if rec.CampaignID != "" {
		campaign = &rec.CampaignID
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO llm_calls
		(campaign_id, kind, model, raw_response, validation_errors, repaired,
		 input_tokens, output_tokens, latency_ms, stop_reason, cache_read_tokens, cache_creation_tokens)
		VALUES ($1::uuid, $2, $3, $4::jsonb, $5::jsonb, $6, $7, $8, $9, $10, $11, $12)`,
		campaign, string(rec.Kind), rec.Model, string(rawJSON), string(errsJSON), rec.Repaired,
		rec.Usage.Input, rec.Usage.Output, int(rec.Latency.Milliseconds()), string(rec.Stop),
		rec.Usage.CacheRead, rec.Usage.CacheCreation)
	if err != nil {
		return fmt.Errorf("llm: insert llm_calls: %w", err)
	}
	return nil
}
