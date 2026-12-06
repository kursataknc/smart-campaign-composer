import { describe, expect, it, vi } from 'vitest'
import { createClient } from './client'

const ok = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

describe('list, failed and resend requests', () => {
  it('builds the paged URLs and posts a JSON body for a resend', async () => {
    const fetchImpl = vi.fn(async (_u: string, _i?: RequestInit) => ok({}))
    const c = createClient({ fetchImpl: fetchImpl as never })
    await c.listCampaigns()
    await c.listCampaigns('abc')
    await c.failedMessages('id1')
    await c.failedMessages('id1', 7)
    await c.retryFailed('id1', { round: 1, confirm_ambiguous: true })
    expect(fetchImpl.mock.calls.map((x) => `${x[1]?.method} ${x[0]}`)).toEqual([
      'GET /api/campaigns',
      'GET /api/campaigns?before=abc',
      'GET /api/campaigns/id1/messages/failed',
      'GET /api/campaigns/id1/messages/failed?after=7',
      'POST /api/campaigns/id1/retry-failed',
    ])
    expect(fetchImpl.mock.calls[4]![1]).toMatchObject({ body: '{"round":1,"confirm_ambiguous":true}', headers: { 'Content-Type': 'application/json' } })
  })
})
