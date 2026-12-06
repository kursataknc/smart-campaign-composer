// Shapes of the backend's JSON, read from backend/internal/api/{handlers,events,sse}.go.
export interface Audience {
  sms: number
  email: number
  total: number
}

export interface Segment {
  rule: unknown
  audience: Audience
  warnings: string[]
}

export interface Content {
  revision: number
  source: string
  sms_body: string
  email_subject: string
  email_body: string
  // Longest first name, in code points, this revision was validated with: what
  // approval uses. 0 when nobody was reachable.
  max_first_name_runes: number
}

export interface ContentFields {
  sms_body: string
  email_subject: string
  email_body: string
}

export interface Approval {
  approved_at: string
  // When the messages become due (RFC 3339, UTC); null or absent: sent at approval.
  send_at?: string | null
  audience: Audience
  queued: Audience
  skipped_over_limit: number
  warnings: string[]
}

export type CampaignStatus = 'draft' | 'approved' | 'sending' | 'completed' | 'cancelled'

export interface Campaign {
  id: string
  brief: string
  status: CampaignStatus
  model: string
  created_at: string
  segment: Segment | null
  content: Content | null
  approval: Approval | null
  // Set when the campaign was cancelled before sending started.
  cancelled_at?: string | null
}

export interface Counts {
  queued: number
  sending: number
  sent: number
  failed: number
  skipped: number
}

export interface Progress {
  status: CampaignStatus
  total: number
  sms: Counts
  email: Counts
  warnings: string[]
}

// What the content stream yields once typed. `preview` is display only, exactly
// one `final` (already stored) or one `error` ends a healthy stream.
export type StreamEvent =
  | { kind: 'preview'; draft: ContentFields }
  | { kind: 'retry' }
  | { kind: 'final'; content: Content; repaired: boolean }
  | { kind: 'error'; code: string }

export interface CampaignListItem {
  id: string
  brief: string
  status: CampaignStatus
  model: string
  created_at: string
  approved_at: string | null
  send_at?: string | null
  messages: { total: number; sent: number; failed: number; skipped: number }
}

export interface CampaignPage {
  campaigns: CampaignListItem[]
  next_before: string | null
}

// Codes and numbers only: the server sends no address, name or provider text.
export interface FailedMessage {
  id: number
  user_id: number
  channel: 'sms' | 'email'
  tries: number
  outcome: string
  http_status: number | null
  ambiguous: boolean
}

// How many people would get, from a draft, the text another campaign already
// sent or queued for them. Counts only; it never blocks an approval.
export interface RepeatNotice {
  revision: number
  sms: number
  email: number
  total: number
  // People with any message from another campaign, whatever its text; never
  // fewer than the exact counts above.
  contacted_sms: number
  contacted_email: number
  contacted_total: number
}

export interface FailedPage {
  total: number
  ambiguous: number
  // The resend round as read now (a resend must name it) and the cap.
  retry_round: number
  max_retry_rounds: number
  messages: FailedMessage[]
  next_after: number | null
}

// What a resend sends: the round the page saw and whether the user confirmed
// that messages which may already have been delivered are sent again.
export interface ResendRequest {
  round: number
  confirm_ambiguous: boolean
}

export interface ResendResult {
  requeued: number
  campaign: Campaign
}
