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
