package api

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
)

func TestProblem_Mapping(t *testing.T) {
	over := fmt.Errorf("%w: %w: sms_body too long", content.ErrInvalidContent, content.ErrOverLimit)
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{campaign.ErrNotFound, 404, "not_found"},
		{campaign.ErrInvalidState, 409, "invalid_state"},
		{campaign.ErrRetryRoundStale, 409, "retry_round_stale"},
		{campaign.ErrRetryLimit, 409, "retry_limit_reached"},
		{campaign.ErrRetryConfirmation, 409, "retry_confirmation_required"},
		{campaign.ErrNoSegment, 409, "segment_missing"},
		{campaign.ErrNoContent, 409, "content_missing"},
		{campaign.ErrEmptyAudience, 409, "empty_audience"},
		{campaign.ErrContentChanged, 409, "content_changed"},
		{campaign.ErrRevisionRequired, 400, "revision_required"},
		{campaign.ErrBriefInvalid, 400, "brief_invalid"},
		{llm.ErrBriefEmpty, 400, "brief_empty"},
		{fmt.Errorf("%w: 2001 runes", llm.ErrBriefTooLong), 400, "brief_too_long"},
		{over, 422, "content_over_limit"},
		{fmt.Errorf("%w: x", content.ErrInvalidContent), 422, "content_invalid"},
		{llm.ErrRefused, 422, "llm_refused"},
		{&llm.UnsupportedError{Reason: "x"}, 422, "brief_unsupported"},
		{fmt.Errorf("%w: secret", llm.ErrInvalidOutput), 502, "llm_invalid_output"},
		{llm.ErrTruncated, 502, "llm_truncated"},
		{fmt.Errorf("%w: boom", llm.ErrProvider), 502, "llm_unavailable"},
		{fmt.Errorf("%w: bad", llm.ErrConfig), 503, "llm_misconfigured"},
		{errors.New("pgx: connection refused"), 500, "internal"},
	} {
		if s, c := problem(tc.err); s != tc.status || c != tc.code {
			t.Errorf("%v -> %d %s, want %d %s", tc.err, s, c, tc.status, tc.code)
		}
		if _, ok := messages[tc.code]; !ok {
			t.Errorf("code %s has no fixed message", tc.code)
		}
	}
	if s, _ := problem(context.Canceled); s != 0 {
		t.Errorf("a cancelled request must map to status 0 (no write), got %d", s)
	}
}
