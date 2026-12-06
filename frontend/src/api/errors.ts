// One error type for everything the API client can fail with. `code` is the
// backend's fixed error code, or one of the client-side codes below when no
// JSON error body exists (a proxy answered, the network failed).
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly campaignId?: string

  // The model's explanation of brief_unsupported: untrusted text, shown as text.
  readonly reason?: string

  constructor(status: number, code: string, message = code, campaignId?: string, reason?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.campaignId = campaignId
    this.reason = reason
  }
}

// Client-side codes for failures that carry no backend error body.
const proxyCodes: Record<number, string> = { 413: 'body_too_large', 502: 'bad_gateway', 504: 'gateway_timeout' }

export function networkError(): ApiError {
  return new ApiError(0, 'network')
}

// errorFromResponse turns a non-success (or non-SSE) response into an ApiError.
// A JSON body in the backend's {"error":{code,message}} shape keeps its code;
// anything else (nginx's HTML for 413/502/504, an empty body) maps by status
// and its text is never read into the error.
export async function errorFromResponse(res: Response): Promise<ApiError> {
  const type = res.headers.get('Content-Type') ?? ''
  if (type.includes('application/json')) {
    try {
      const body: unknown = await res.json()
      const e = (body as { error?: { code?: unknown; message?: unknown; campaign_id?: unknown; reason?: unknown } } | null)?.error
      if (e && typeof e.code === 'string' && e.code !== '') {
        return new ApiError(res.status, e.code, typeof e.message === 'string' ? e.message : e.code, typeof e.campaign_id === 'string' ? e.campaign_id : undefined, e.code === 'brief_unsupported' && typeof e.reason === 'string' ? e.reason : undefined)
      }
    } catch {
      // fall through to the status mapping
    }
  }
  return new ApiError(res.status, proxyCodes[res.status] ?? 'bad_response')
}

const generic = 'Something went wrong. Try again.'

// One UI sentence per error code. Backend codes come from
// backend/internal/api/errors.go (a test fails when a new one is not mapped
// here); the rest are raised by the client itself. Unknown codes get the
// generic sentence, never the raw text.
const messages: Record<string, string> = {
  invalid_request: 'The request was not valid. Reload the page and try again.',
  brief_empty: 'The brief is empty. Describe the campaign you want.',
  brief_too_long: 'The brief is too long (limit: 2000 characters).',
  brief_invalid: 'The brief contains control characters. Remove them and try again.',
  not_found: 'Campaign not found.',
  body_too_large: 'The request is too large.',
  unsupported_media_type: 'The request could not be sent. Reload the page and try again.',
  invalid_state: 'The campaign is not in a state that allows this.',
  retry_round_stale: 'This campaign was resent from another page, or this page is out of date. The list was read again: check it and resend if you still want to.',
  retry_limit_reached: 'This campaign has used all its resend rounds.',
  retry_confirmation_required: 'Some failed messages may already have been delivered. Tick the box to confirm that they may be sent again.',
  send_at_invalid: 'The send time could not be read. Pick it again.',
  send_at_in_past: 'The send time is in the past. Pick a time from now on.',
  send_at_too_far: 'The send time is more than 30 days away. Pick an earlier time.',
  cancel_too_late: 'Sending has already started, so this campaign can no longer be cancelled.',
  segment_missing: 'The campaign has no audience yet.',
  content_missing: 'The campaign has no content yet.',
  revision_required: 'The content version could not be determined. Reload and try again.',
  content_changed: 'The content changed elsewhere. Reload to review the current version.',
  empty_audience: 'Nobody can receive this campaign, so it cannot be approved.',
  content_invalid: 'The content is not valid (empty, an unknown {{variable}} or forbidden characters).',
  content_over_limit: 'The content is over a length limit (SMS 160, email subject 80 characters, measured with the longest first name in the audience).',
  brief_unsupported: 'This audience cannot be expressed with the available data.',
  llm_refused: 'The AI declined this request. Rephrase the brief.',
  llm_invalid_output: 'The AI answered in an invalid format, even after one retry. Try again or change the brief.',
  llm_truncated: 'The AI’s answer was cut off. Try again.',
  llm_unavailable: 'The AI service is unavailable. Try again later.',
  llm_misconfigured: 'The AI service is not configured correctly.',
  internal: 'Something went wrong on the server. Try again.',
  unavailable: 'The service is not ready. Try again in a moment.',
  network: 'Could not reach the server. Check your connection and try again.',
  bad_gateway: 'The server is not reachable right now. Try again in a moment.',
  gateway_timeout: 'The server took too long to answer. Try again.',
  bad_response: generic,
  stream_ended: 'The content stream ended before the result arrived. Generate again.',
  bad_event: 'The server sent an event this page could not read. Generate again.',
}

export function messageFor(code: string): string {
  return Object.hasOwn(messages, code) ? messages[code]! : generic
}
