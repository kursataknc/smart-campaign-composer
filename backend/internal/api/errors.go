package api

import (
	"context"
	"errors"
	"net/http"

	"smartcampaign/internal/campaign"
	"smartcampaign/internal/content"
	"smartcampaign/internal/llm"
)

// messages is the only text a client ever sees for an error: one fixed
// sentence per code. Error values (which may quote model output, user text or
// database details) never reach a response. The single exception (ADR-0009) is
// the "reason" field of brief_unsupported: model text, bounded and stripped of
// control and invisible characters by internal/llm, never logged.
var messages = map[string]string{
	"invalid_request":             "The request body is not valid for this endpoint.",
	"brief_empty":                 "The brief is empty.",
	"brief_too_long":              "The brief is too long (limit: 2000 characters).",
	"brief_invalid":               "The brief contains control characters.",
	"not_found":                   "Campaign not found.",
	"body_too_large":              "The request body is too large.",
	"unsupported_media_type":      "Content-Type must be application/json.",
	"invalid_state":               "The campaign is not in a state that allows this.",
	"retry_round_stale":           "This campaign was resent from another page or the page is out of date. Reload and check the failed messages again.",
	"retry_limit_reached":         "This campaign has used all its resend rounds.",
	"retry_confirmation_required": "Some failed messages may already have been delivered. Confirm that they may be sent again.",
	"send_at_invalid":             "The send time is not a valid RFC 3339 date and time with an offset (for example 2026-12-02T13:00:00Z).",
	"send_at_in_past":             "The send time is in the past.",
	"send_at_too_far":             "The send time is too far ahead (limit: 30 days).",
	"cancel_too_late":             "Sending has already started, so this campaign can no longer be cancelled.",
	"segment_missing":             "The campaign has no audience yet.",
	"content_missing":             "The campaign has no content yet.",
	"revision_required":           "Approval must name the content revision you reviewed.",
	"content_changed":             "The content changed after the revision you reviewed. Review the current content and approve again.",
	"empty_audience":              "Nobody can receive this campaign. Approve again with allow_empty_audience to confirm.",
	"content_invalid":             "The content is not valid (empty, unknown {{variable}} or forbidden characters).",
	"content_over_limit":          "The content is over a length limit (SMS 160, email subject 80 characters, measured with the longest first name).",
	"brief_unsupported":           "This audience cannot be expressed with the available data.",
	"llm_refused":                 "The AI declined this request. Rephrase the brief.",
	"llm_invalid_output":          "The AI's answer was invalid even after one retry. Try again or change the brief.",
	"llm_truncated":               "The AI's answer was cut off. Try again.",
	"llm_unavailable":             "The AI service is unavailable. Try again later.",
	"llm_misconfigured":           "The AI service is not configured correctly.",
	"internal":                    "Something went wrong.",
	"unavailable":                 "The service is not ready.",
}

// problem maps an error to an HTTP status and a code from messages. Status 0
// means the client went away and nothing should be written.
func problem(err error) (int, string) {
	switch {
	case errors.Is(err, context.Canceled):
		return 0, ""
	case errors.Is(err, campaign.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, campaign.ErrBadPage):
		return http.StatusBadRequest, "invalid_request"
	case errors.Is(err, campaign.ErrBriefInvalid):
		return http.StatusBadRequest, "brief_invalid"
	case errors.Is(err, llm.ErrBriefEmpty):
		return http.StatusBadRequest, "brief_empty"
	case errors.Is(err, llm.ErrBriefTooLong):
		return http.StatusBadRequest, "brief_too_long"
	case errors.Is(err, campaign.ErrInvalidState):
		return http.StatusConflict, "invalid_state"
	case errors.Is(err, campaign.ErrRetryRoundStale):
		return http.StatusConflict, "retry_round_stale"
	case errors.Is(err, campaign.ErrRetryLimit):
		return http.StatusConflict, "retry_limit_reached"
	case errors.Is(err, campaign.ErrRetryConfirmation):
		return http.StatusConflict, "retry_confirmation_required"
	case errors.Is(err, campaign.ErrSendAtPast):
		return http.StatusUnprocessableEntity, "send_at_in_past"
	case errors.Is(err, campaign.ErrSendAtTooFar):
		return http.StatusUnprocessableEntity, "send_at_too_far"
	case errors.Is(err, campaign.ErrCancelTooLate):
		return http.StatusConflict, "cancel_too_late"
	case errors.Is(err, campaign.ErrNoSegment):
		return http.StatusConflict, "segment_missing"
	case errors.Is(err, campaign.ErrNoContent):
		return http.StatusConflict, "content_missing"
	case errors.Is(err, campaign.ErrRevisionRequired):
		return http.StatusBadRequest, "revision_required"
	case errors.Is(err, campaign.ErrContentChanged):
		return http.StatusConflict, "content_changed"
	case errors.Is(err, campaign.ErrEmptyAudience):
		return http.StatusConflict, "empty_audience"
	case errors.Is(err, llm.ErrUnsupported):
		return http.StatusUnprocessableEntity, "brief_unsupported"
	case errors.Is(err, llm.ErrRefused):
		return http.StatusUnprocessableEntity, "llm_refused"
	case errors.Is(err, llm.ErrInvalidOutput):
		return http.StatusBadGateway, "llm_invalid_output"
	case errors.Is(err, llm.ErrTruncated):
		return http.StatusBadGateway, "llm_truncated"
	case errors.Is(err, llm.ErrConfig):
		return http.StatusServiceUnavailable, "llm_misconfigured"
	case errors.Is(err, llm.ErrProvider):
		return http.StatusBadGateway, "llm_unavailable"
	case errors.Is(err, content.ErrOverLimit):
		return http.StatusUnprocessableEntity, "content_over_limit"
	case errors.Is(err, content.ErrInvalidContent):
		return http.StatusUnprocessableEntity, "content_invalid"
	default:
		return http.StatusInternalServerError, "internal"
	}
}

// isLLM says whether an error text may quote model output: such errors are
// logged by code only.
func isLLM(err error) bool {
	for _, e := range []error{llm.ErrUnsupported, llm.ErrRefused, llm.ErrInvalidOutput, llm.ErrTruncated, llm.ErrConfig, llm.ErrProvider} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}
