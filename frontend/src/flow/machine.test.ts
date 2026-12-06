import { describe, expect, it } from 'vitest'
import { emptyAudience, makeCampaign, makeContent } from '../test/fakes'
import { canApprove, transition, type FlowState } from './machine'

const campaign = makeCampaign()
const audience: FlowState = { phase: 'audience', campaign }
const streaming = (draft: { sms_body: string; email_subject: string; email_body: string } | null = null): FlowState => ({ phase: 'streaming', campaign, draft, retrying: false })
const review = (rev = 1): FlowState => ({ phase: 'review', campaign, content: makeContent({ revision: rev }) })
const run = (s: FlowState, ...evs: Parameters<typeof transition>[1][]) => evs.reduce(transition, s)

describe('transition: streaming', () => {
  it('previews never leave streaming and only update the draft', () => {
    const s = run(audience, { type: 'generate' }, { type: 'preview', draft: { sms_body: 'a', email_subject: '', email_body: '' } }, { type: 'preview', draft: { sms_body: 'ab', email_subject: 'x', email_body: '' } })
    expect(s).toMatchObject({ phase: 'streaming', draft: { sms_body: 'ab', email_subject: 'x' } })
  })

  it('exactly one final moves to review', () => {
    const c = makeContent({ revision: 3 })
    expect(run(streaming(), { type: 'final', content: c })).toEqual({ phase: 'review', campaign, content: c })
  })

  it('records that the final was repaired', () => {
    const c = makeContent()
    expect(run(streaming(), { type: 'final', content: c, repaired: true })).toMatchObject({ phase: 'review', repaired: true })
  })

  it('ignores a second final and any event after final', () => {
    const first = makeContent({ revision: 1 })
    const s = run(streaming(), { type: 'final', content: first }, { type: 'final', content: makeContent({ revision: 9 }) }, { type: 'preview', draft: { sms_body: 'late', email_subject: '', email_body: '' } }, { type: 'retry' }, { type: 'stream-error', code: 'llm_truncated' })
    expect(s).toEqual({ phase: 'review', campaign, content: first })
  })

  it('retry clears the draft and stays streaming', () => {
    const s = run(streaming({ sms_body: 'x', email_subject: 'y', email_body: 'z' }), { type: 'retry' })
    expect(s).toEqual({ phase: 'streaming', campaign, draft: null, retrying: true })
  })

  it('the first preview after a retry ends the retrying notice', () => {
    const s = run(streaming(), { type: 'retry' }, { type: 'preview', draft: { sms_body: 'n', email_subject: '', email_body: '' } })
    expect(s).toMatchObject({ phase: 'streaming', retrying: false })
  })

  it('error clears the draft and returns to audience with the code', () => {
    expect(run(streaming({ sms_body: 'x', email_subject: '', email_body: '' }), { type: 'stream-error', code: 'llm_invalid_output' })).toEqual({ phase: 'audience', campaign, error: 'llm_invalid_output' })
  })

  it('a stream that ends without final or error is an error, never an approvable state', () => {
    const s = run(streaming({ sms_body: 'x', email_subject: '', email_body: '' }), { type: 'stream-ended' })
    expect(s).toEqual({ phase: 'audience', campaign, error: 'stream_ended' })
    expect(canApprove(s).ok).toBe(false)
  })

  it('stream-ended after a final changes nothing', () => {
    const s = run(streaming(), { type: 'final', content: makeContent() }, { type: 'stream-ended' })
    expect(s.phase).toBe('review')
  })

  it('an abort returns to audience without an error', () => {
    expect(run(streaming(), { type: 'stream-aborted' })).toEqual({ phase: 'audience', campaign })
  })

  it('generate is only possible from audience', () => {
    expect(run(review(), { type: 'generate' }).phase).toBe('review')
    expect(run(audience, { type: 'generate' }).phase).toBe('streaming')
  })
})

describe('transition: edit and approve', () => {
  it('a saved edit replaces the revision the approve body will carry', () => {
    const s = run(review(1), { type: 'save-start' }, { type: 'saved', content: makeContent({ revision: 2, source: 'human_edit' }) })
    expect(s).toMatchObject({ phase: 'review', content: { revision: 2 } })
  })

  it('a failed save keeps the old content and shows the error', () => {
    const s = run(review(1), { type: 'save-start' }, { type: 'save-failed', code: 'content_over_limit' })
    expect(s).toMatchObject({ phase: 'review', content: { revision: 1 }, error: 'content_over_limit' })
  })

  it('content_changed makes the state stale', () => {
    const s = run(review(1), { type: 'approve-start' }, { type: 'approve-failed', code: 'content_changed' })
    expect(s.phase).toBe('stale')
    expect(canApprove(s).ok).toBe(false)
  })

  it('another approve failure returns to review with the error', () => {
    expect(run(review(), { type: 'approve-start' }, { type: 'approve-failed', code: 'internal' })).toMatchObject({ phase: 'review', error: 'internal' })
  })

  it('reloading from stale shows the fresh revision', () => {
    const fresh = makeCampaign({ content: makeContent({ revision: 5 }) })
    expect(run(review(1), { type: 'approve-start' }, { type: 'approve-failed', code: 'content_changed' }, { type: 'restored', campaign: fresh })).toMatchObject({ phase: 'review', content: { revision: 5 } })
  })

  it('approved is terminal: a second approve-start does nothing', () => {
    const done = makeCampaign({ status: 'approved' })
    const s = run(review(), { type: 'approve-start' }, { type: 'approved', campaign: done }, { type: 'approve-start' })
    expect(s).toEqual({ phase: 'approved', campaign: done })
  })

  it('approve-start outside review is ignored', () => {
    for (const s of [audience, streaming(), { phase: 'approving', campaign, content: makeContent() } as FlowState]) {
      expect(run(s, { type: 'approve-start' }).phase).toBe(s.phase)
    }
  })
})

describe('transition: restore', () => {
  it('maps the stored campaign to a phase', () => {
    expect(run({ phase: 'loading' }, { type: 'restored', campaign: makeCampaign() }).phase).toBe('audience')
    expect(run({ phase: 'loading' }, { type: 'restored', campaign: makeCampaign({ content: makeContent() }) }).phase).toBe('review')
    for (const status of ['approved', 'sending', 'completed'] as const) {
      expect(run({ phase: 'loading' }, { type: 'restored', campaign: makeCampaign({ status, content: makeContent() }) }).phase).toBe('approved')
    }
  })

  it('a draft without a rule is a failure, not an audience', () => {
    expect(run({ phase: 'loading' }, { type: 'restored', campaign: makeCampaign({ segment: null }) })).toMatchObject({ phase: 'failed', code: 'segment_missing' })
  })

  it('not found and failures', () => {
    expect(run({ phase: 'loading' }, { type: 'restore-failed', code: 'not_found', status: 404 }).phase).toBe('notfound')
    expect(run({ phase: 'loading' }, { type: 'restore-failed', code: 'network', status: 0 })).toMatchObject({ phase: 'failed', code: 'network' })
  })

  it('a restored campaign is ignored unless a load is pending (or a stale/failed page reloads)', () => {
    const other = makeCampaign({ id: 'other' })
    expect(run(audience, { type: 'restored', campaign: other })).toEqual(audience)
    expect(run(review(), { type: 'restored', campaign: other }).phase).toBe('review')
    expect(run(streaming(), { type: 'restored', campaign: other }).phase).toBe('streaming')
  })

  it('create success, failure and reset', () => {
    expect(run({ phase: 'empty' }, { type: 'create-start' }).phase).toBe('creating')
    expect(run({ phase: 'creating' }, { type: 'created', campaign })).toEqual({ phase: 'audience', campaign })
    expect(run({ phase: 'creating' }, { type: 'create-failed', code: 'llm_refused' })).toEqual({ phase: 'empty', error: 'llm_refused' })
    expect(run(review(), { type: 'reset' })).toEqual({ phase: 'empty' })
  })
})

describe('canApprove', () => {
  it('is true only in review with an audience', () => {
    expect(canApprove(review())).toEqual({ ok: true })
  })

  it.each([
    ['empty', { phase: 'empty' } as FlowState],
    ['audience', audience],
    ['streaming', streaming()],
    ['saving', { phase: 'saving', campaign, content: makeContent() } as FlowState],
    ['approving', { phase: 'approving', campaign, content: makeContent() } as FlowState],
    ['stale', { phase: 'stale', campaign, content: makeContent() } as FlowState],
    ['approved', { phase: 'approved', campaign } as FlowState],
  ])('is false in %s with a reason', (_n, s) => {
    const r = canApprove(s)
    expect(r.ok).toBe(false)
    expect(r.reason).toBeTruthy()
  })

  it('is false when the audience is empty, with the reason', () => {
    const c = makeCampaign({ segment: emptyAudience() })
    const r = canApprove({ phase: 'review', campaign: c, content: makeContent() })
    expect(r.ok).toBe(false)
    expect(r.reason).toMatch(/nobody/i)
  })

  it('is false when the audience total is 0 even without the warning', () => {
    const c = makeCampaign({ segment: { rule: {}, audience: { sms: 0, email: 0, total: 0 }, warnings: [] } })
    expect(canApprove({ phase: 'review', campaign: c, content: makeContent() }).ok).toBe(false)
  })

  it('is false with unsaved edits', () => {
    const r = canApprove(review(), { dirty: true })
    expect(r.ok).toBe(false)
    expect(r.reason).toMatch(/save/i)
  })
})

describe('scheduled sending', () => {
  const approvedState: FlowState = { phase: 'approved', campaign: makeCampaign({ status: 'approved' }) }

  it('a refreshed campaign replaces the approved one (after a cancel, or a cancel that came too late)', () => {
    const cancelled = makeCampaign({ status: 'cancelled' })
    expect(run(approvedState, { type: 'refreshed', campaign: cancelled })).toEqual({ phase: 'approved', campaign: cancelled })
  })

  it('a refreshed campaign is ignored outside the approved phase', () => {
    expect(run(review(), { type: 'refreshed', campaign: makeCampaign({ status: 'cancelled' }) })).toEqual(review())
  })

  it('a schedule problem closes Approve with its reason, and no problem leaves it as it was', () => {
    expect(canApprove(review(), { scheduleProblem: 'The send time is in the past.' })).toEqual({ ok: false, reason: 'The send time is in the past.' })
    expect(canApprove(review(), { scheduleProblem: null })).toEqual({ ok: true })
  })

  it('unsaved changes still come first', () => {
    expect(canApprove(review(), { dirty: true, scheduleProblem: 'x' }).reason).toMatch(/save your changes/i)
  })
})
