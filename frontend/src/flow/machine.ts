import type { Campaign, Content, ContentFields } from '../api/types'

// The whole page flow as one pure state machine. Components render a state and
// send events; none of them holds a "can approve" boolean of its own.
export type FlowState =
  | { phase: 'empty'; error?: string; reason?: string }
  | { phase: 'creating' }
  | { phase: 'loading' }
  | { phase: 'notfound' }
  | { phase: 'failed'; code: string; campaign?: Campaign }
  | { phase: 'audience'; campaign: Campaign; error?: string }
  | { phase: 'streaming'; campaign: Campaign; draft: ContentFields | null; retrying: boolean }
  | { phase: 'review'; campaign: Campaign; content: Content; repaired?: boolean; error?: string }
  | { phase: 'saving'; campaign: Campaign; content: Content }
  | { phase: 'approving'; campaign: Campaign; content: Content }
  | { phase: 'stale'; campaign: Campaign; content: Content }
  | { phase: 'approved'; campaign: Campaign }

export type FlowEvent =
  | { type: 'create-start' }
  | { type: 'created'; campaign: Campaign }
  | { type: 'create-failed'; code: string; reason?: string }
  | { type: 'restore-start' }
  | { type: 'restored'; campaign: Campaign }
  | { type: 'restore-failed'; code: string; status: number }
  | { type: 'generate' }
  | { type: 'preview'; draft: ContentFields }
  | { type: 'retry' }
  | { type: 'final'; content: Content; repaired?: boolean }
  | { type: 'stream-error'; code: string }
  | { type: 'stream-ended' }
  | { type: 'stream-aborted' }
  | { type: 'save-start' }
  | { type: 'saved'; content: Content }
  | { type: 'save-failed'; code: string }
  | { type: 'approve-start' }
  | { type: 'approved'; campaign: Campaign }
  | { type: 'approve-failed'; code: string }
  | { type: 'resent'; campaign: Campaign }
  | { type: 'refreshed'; campaign: Campaign } // the campaign as the server has it now (after a cancel)
  | { type: 'reset' }

function fromCampaign(c: Campaign): FlowState {
  if (c.status !== 'draft') return { phase: 'approved', campaign: c }
  if (!c.segment) return { phase: 'failed', code: 'segment_missing', campaign: c }
  if (c.content) return { phase: 'review', campaign: c, content: c.content }
  return { phase: 'audience', campaign: c }
}

export function transition(s: FlowState, e: FlowEvent): FlowState {
  switch (e.type) {
    case 'create-start':
      return s.phase === 'empty' ? { phase: 'creating' } : s
    case 'created':
      return s.phase === 'creating' ? { phase: 'audience', campaign: e.campaign } : s
    case 'create-failed':
      return s.phase === 'creating' ? { phase: 'empty', error: e.code, reason: e.reason } : s
    case 'restore-start':
      return { phase: 'loading' }
    case 'restored':
      return s.phase === 'loading' || s.phase === 'stale' || s.phase === 'failed' ? fromCampaign(e.campaign) : s
    case 'restore-failed':
      if (s.phase !== 'loading' && s.phase !== 'stale') return s
      return e.status === 404 ? { phase: 'notfound' } : { phase: 'failed', code: e.code, campaign: 'campaign' in s ? s.campaign : undefined }
    case 'generate':
      return s.phase === 'audience' ? { phase: 'streaming', campaign: s.campaign, draft: null, retrying: false } : s
    case 'preview':
      return s.phase === 'streaming' ? { ...s, draft: e.draft, retrying: false } : s
    case 'retry':
      return s.phase === 'streaming' ? { ...s, draft: null, retrying: true } : s
    case 'final': {
      if (s.phase !== 'streaming') return s
      const next: FlowState = { phase: 'review', campaign: s.campaign, content: e.content }
      if (e.repaired) next.repaired = true
      return next
    }
    case 'stream-error':
      return s.phase === 'streaming' ? { phase: 'audience', campaign: s.campaign, error: e.code } : s
    case 'stream-ended':
      return s.phase === 'streaming' ? { phase: 'audience', campaign: s.campaign, error: 'stream_ended' } : s
    case 'stream-aborted':
      return s.phase === 'streaming' ? { phase: 'audience', campaign: s.campaign } : s
    case 'save-start':
      return s.phase === 'review' ? { phase: 'saving', campaign: s.campaign, content: s.content } : s
    case 'saved':
      return s.phase === 'saving' ? { phase: 'review', campaign: s.campaign, content: e.content } : s
    case 'save-failed':
      return s.phase === 'saving' ? { phase: 'review', campaign: s.campaign, content: s.content, error: e.code } : s
    case 'approve-start':
      return s.phase === 'review' ? { phase: 'approving', campaign: s.campaign, content: s.content } : s
    case 'approved':
      return s.phase === 'approving' ? { phase: 'approved', campaign: e.campaign } : s
    case 'approve-failed':
      if (s.phase !== 'approving') return s
      return e.code === 'content_changed' ? { phase: 'stale', campaign: s.campaign, content: s.content } : { phase: 'review', campaign: s.campaign, content: s.content, error: e.code }
    case 'resent':
      return s.phase === 'approved' ? fromCampaign(e.campaign) : s
    case 'refreshed':
      return s.phase === 'approved' ? fromCampaign(e.campaign) : s
    case 'reset':
      return { phase: 'empty' }
  }
}

export interface Approvable {
  ok: boolean
  reason?: string
}

// canApprove is the single source of the Approve button's state and of the
// reason shown next to it when it is closed. `dirty` means the editor holds
// text that is not stored yet: Approve acts on the stored revision only.
// `scheduleProblem` is why the picked send time cannot be used (lib/schedule).
export function canApprove(s: FlowState, opts: { dirty?: boolean; scheduleProblem?: string | null } = {}): Approvable {
  switch (s.phase) {
    case 'review': {
      const seg = s.campaign.segment
      if (!seg || seg.audience.total === 0 || seg.warnings.includes('empty_audience')) {
        return { ok: false, reason: 'Nobody can receive this campaign, so it cannot be approved. Change the brief and start again.' }
      }
      if (opts.dirty) return { ok: false, reason: 'Save your changes before approving.' }
      if (opts.scheduleProblem) return { ok: false, reason: opts.scheduleProblem }
      return { ok: true }
    }
    case 'streaming':
      return { ok: false, reason: 'Wait until the content has finished generating.' }
    case 'saving':
      return { ok: false, reason: 'Saving your changes…' }
    case 'approving':
      return { ok: false, reason: 'Approving…' }
    case 'stale':
      return { ok: false, reason: 'The content changed elsewhere. Reload to review the current version.' }
    case 'approved':
      return { ok: false, reason: 'This campaign is already approved.' }
    default:
      return { ok: false, reason: 'Generate the content first.' }
  }
}
